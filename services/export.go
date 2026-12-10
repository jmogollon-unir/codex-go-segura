package services

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"ticketflow/internal/pdfdoc"
	"ticketflow/models"
	"ticketflow/repositories"
)

var (
	ErrExportName     = errors.New("invalid export filename")
	ErrExportFormat   = errors.New("invalid export format")
	ErrExportTooLarge = errors.New("export exceeds configured limits")
)

const MaxExportRows = 1000
const MaxExportBytes = 4 << 20

var exportNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

type ExportData interface {
	List(context.Context, models.User, *int64, models.TicketFilter) (models.TicketPage, error)
	MonthlySummary(context.Context, models.User, *int64, string) ([]models.AgentMonthlySummary, error)
}
type ExportService struct {
	Tickets ExportData
	Audit   repositories.Audit
}
type ExportFile struct {
	Name        string
	ContentType string
	Data        []byte
}

func (s ExportService) TicketsFile(ctx context.Context, actor models.User, orgID *int64, filter models.TicketFilter, format, name string) (ExportFile, error) {
	if !validExportFormat(format) {
		return ExportFile{}, ErrExportFormat
	}
	base, e := validExportBase(name)
	if e != nil {
		return ExportFile{}, e
	}
	rows, e := s.ticketRows(ctx, actor, orgID, filter)
	if e != nil {
		return ExportFile{}, e
	}
	switch strings.ToLower(format) {
	case "csv":
		data, e := ticketCSV(rows)
		if e != nil {
			return ExportFile{}, e
		}
		return s.auditedFile(ctx, actor, base, "csv", "text/csv; charset=utf-8", data, "ticket.export", map[string]any{"format": "csv", "rows": len(rows)})
	case "pdf":
		data, e := ticketPDF(rows)
		if e != nil {
			return ExportFile{}, e
		}
		return s.auditedFile(ctx, actor, base, "pdf", "application/pdf", data, "ticket.export", map[string]any{"format": "pdf", "rows": len(rows)})
	case "zip":
		csvData, e := ticketCSV(rows)
		if e != nil {
			return ExportFile{}, e
		}
		pdfData, e := ticketPDF(rows)
		if e != nil {
			return ExportFile{}, e
		}
		data, e := archiveFiles(base, csvData, pdfData)
		if e != nil {
			return ExportFile{}, e
		}
		return s.auditedFile(ctx, actor, base, "zip", "application/zip", data, "ticket.export", map[string]any{"format": "zip", "rows": len(rows)})
	default:
		return ExportFile{}, ErrExportFormat
	}
}
func (s ExportService) MonthlyFile(ctx context.Context, actor models.User, orgID *int64, month, format, name string) (ExportFile, error) {
	if !validExportFormat(format) {
		return ExportFile{}, ErrExportFormat
	}
	base, e := validExportBase(name)
	if e != nil {
		return ExportFile{}, e
	}
	items, e := s.Tickets.MonthlySummary(ctx, actor, orgID, month)
	if e != nil {
		return ExportFile{}, e
	}
	if len(items) > MaxExportRows {
		return ExportFile{}, ErrExportTooLarge
	}
	switch strings.ToLower(format) {
	case "csv":
		data, e := summaryCSV(items, month)
		if e != nil {
			return ExportFile{}, e
		}
		return s.auditedFile(ctx, actor, base, "csv", "text/csv; charset=utf-8", data, "report.monthly_export", map[string]any{"format": "csv", "month": month, "rows": len(items)})
	case "pdf":
		data, e := summaryPDF(items, month)
		if e != nil {
			return ExportFile{}, e
		}
		return s.auditedFile(ctx, actor, base, "pdf", "application/pdf", data, "report.monthly_export", map[string]any{"format": "pdf", "month": month, "rows": len(items)})
	case "zip":
		csvData, e := summaryCSV(items, month)
		if e != nil {
			return ExportFile{}, e
		}
		pdfData, e := summaryPDF(items, month)
		if e != nil {
			return ExportFile{}, e
		}
		data, e := archiveFiles(base, csvData, pdfData)
		if e != nil {
			return ExportFile{}, e
		}
		return s.auditedFile(ctx, actor, base, "zip", "application/zip", data, "report.monthly_export", map[string]any{"format": "zip", "month": month, "rows": len(items)})
	default:
		return ExportFile{}, ErrExportFormat
	}
}
func validExportFormat(format string) bool {
	switch strings.ToLower(format) {
	case "csv", "pdf", "zip":
		return true
	default:
		return false
	}
}
func (s ExportService) ticketRows(ctx context.Context, actor models.User, orgID *int64, f models.TicketFilter) ([]models.Ticket, error) {
	if e := validateFilter(&f); e != nil {
		return nil, e
	}
	f.Page = 1
	f.PageSize = 100
	first, e := s.Tickets.List(ctx, actor, orgID, f)
	if e != nil {
		return nil, e
	}
	if first.Total > MaxExportRows {
		return nil, ErrExportTooLarge
	}
	out := append([]models.Ticket(nil), first.Items...)
	pages := (first.Total + f.PageSize - 1) / f.PageSize
	for p := 2; p <= pages; p++ {
		f.Page = p
		part, e := s.Tickets.List(ctx, actor, orgID, f)
		if e != nil {
			return nil, e
		}
		out = append(out, part.Items...)
		if len(out) > MaxExportRows {
			return nil, ErrExportTooLarge
		}
	}
	return out, nil
}
func validExportBase(name string) (string, error) {
	if name == "" {
		name = "ticketflow-export"
	}
	if !exportNamePattern.MatchString(name) {
		return "", ErrExportName
	}
	return name, nil
}
func fileResult(base, ext, contentType string, data []byte) (ExportFile, error) {
	if len(data) > MaxExportBytes {
		return ExportFile{}, ErrExportTooLarge
	}
	return ExportFile{Name: base + "." + ext, ContentType: contentType, Data: data}, nil
}
func (s ExportService) auditedFile(ctx context.Context, actor models.User, base, ext, contentType string, data []byte, action string, changes any) (ExportFile, error) {
	file, e := fileResult(base, ext, contentType, data)
	if e == nil {
		recordAudit(ctx, s.Audit, actor, action, "export", nil, changes)
	}
	return file, e
}

type cappedBuffer struct {
	bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.max {
		return 0, ErrExportTooLarge
	}
	return b.Buffer.Write(p)
}
func ticketCSV(tickets []models.Ticket) ([]byte, error) {
	b := &cappedBuffer{max: MaxExportBytes}
	w := csv.NewWriter(b)
	_ = w.Write([]string{"id", "organization_id", "title", "description", "priority", "status", "category", "tags", "created_by", "assigned_agent_id", "created_at", "updated_at"})
	for _, t := range tickets {
		assigned := ""
		if t.AssignedAgentID != nil {
			assigned = strconv.FormatInt(*t.AssignedAgentID, 10)
		}
		row := []string{strconv.FormatInt(t.ID, 10), strconv.FormatInt(t.OrganizationID, 10), t.Title, t.Description, t.Priority, t.Status, t.Category, strings.Join(t.Tags, ","), strconv.FormatInt(t.CreatedBy, 10), assigned, t.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"), t.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z07:00")}
		for i := range row {
			row[i] = safeCSVCell(row[i])
		}
		if e := w.Write(row); e != nil {
			return nil, e
		}
	}
	w.Flush()
	if e := w.Error(); e != nil {
		return nil, e
	}
	return b.Bytes(), nil
}
func summaryCSV(items []models.AgentMonthlySummary, month string) ([]byte, error) {
	b := &cappedBuffer{max: MaxExportBytes}
	w := csv.NewWriter(b)
	_ = w.Write([]string{"month", "agent_id", "agent_name", "agent_email", "opened", "closed"})
	for _, item := range items {
		row := []string{month, strconv.FormatInt(item.AgentID, 10), item.Name, item.Email, strconv.Itoa(item.Opened), strconv.Itoa(item.Closed)}
		for i := range row {
			row[i] = safeCSVCell(row[i])
		}
		if e := w.Write(row); e != nil {
			return nil, e
		}
	}
	w.Flush()
	if e := w.Error(); e != nil {
		return nil, e
	}
	return b.Bytes(), nil
}
func safeCSVCell(v string) string {
	trimmed := strings.TrimLeft(v, " \t\r\n")
	if v != "" && (v[0] == '\t' || (len(trimmed) > 0 && (trimmed[0] == '\t' || strings.ContainsRune("=+-@", rune(trimmed[0]))))) {
		return "'" + v
	}
	return v
}
func ticketPDF(tickets []models.Ticket) ([]byte, error) {
	lines := []string{"TicketFlow — resumen de tickets", "ID | Título | Estado | Prioridad | Fecha"}
	for _, t := range tickets {
		lines = append(lines, fmt.Sprintf("%d | %s | %s | %s | %s", t.ID, t.Title, t.Status, t.Priority, t.CreatedAt.UTC().Format("2006-01-02")))
	}
	return pdfdoc.Generate(lines)
}
func summaryPDF(items []models.AgentMonthlySummary, month string) ([]byte, error) {
	lines := []string{"TicketFlow — resumen mensual " + month, "Agente | Correo | Abiertos | Cerrados"}
	for _, item := range items {
		lines = append(lines, fmt.Sprintf("%s | %s | %d | %d", item.Name, item.Email, item.Opened, item.Closed))
	}
	return pdfdoc.Generate(lines)
}
func archiveFiles(base string, csvData, pdfData []byte) ([]byte, error) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, file := range []struct {
		name string
		data []byte
	}{{base + ".csv", csvData}, {base + ".pdf", pdfData}} {
		w, e := zw.Create(file.name)
		if e != nil {
			return nil, e
		}
		if _, e = io.Copy(w, bytes.NewReader(file.data)); e != nil {
			return nil, e
		}
	}
	if e := zw.Close(); e != nil {
		return nil, e
	}
	if b.Len() > MaxExportBytes {
		return nil, ErrExportTooLarge
	}
	return b.Bytes(), nil
}
