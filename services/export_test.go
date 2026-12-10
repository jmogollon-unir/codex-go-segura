package services

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"io"
	"strings"
	"testing"
	"time"

	"ticketflow/models"
	"ticketflow/repositories"
)

func TestTicketExportsCSVFormulaSafetyPDFAndZIP(t *testing.T) {
	f := newTicketFixture(t)
	ctx := context.Background()
	input := fixtureTicket("=1+1", "high", "@security", "formula")
	input.Description = "+payload"
	ticket := f.create(f.customer, f.org1, input)
	_ = f.create(f.otherCustomer, f.org1, fixtureTicket("Private other ticket", "low", "other"))
	exporter := ExportService{Tickets: f.s}
	csvFile, e := exporter.TicketsFile(ctx, f.customer, nil, models.TicketFilter{Page: 1, PageSize: 20}, "csv", "safe_name-2")
	if e != nil {
		t.Fatal(e)
	}
	if csvFile.Name != "safe_name-2.csv" || csvFile.ContentType != "text/csv; charset=utf-8" {
		t.Fatalf("wrong CSV metadata: %#v", csvFile)
	}
	records, e := csv.NewReader(bytes.NewReader(csvFile.Data)).ReadAll()
	if e != nil {
		t.Fatal(e)
	}
	if len(records) != 2 || records[1][2] != "'=1+1" || records[1][3] != "'+payload" || records[1][6] != "'@security" {
		t.Fatalf("CSV injection or visibility failure: %#v", records)
	}
	if strings.Contains(string(csvFile.Data), "Private other ticket") {
		t.Fatal("CSV included another customer's ticket")
	}
	pdfFile, e := exporter.TicketsFile(ctx, f.customer, nil, models.TicketFilter{Page: 1, PageSize: 20}, "pdf", "monthly")
	if e != nil {
		t.Fatal(e)
	}
	if pdfFile.ContentType != "application/pdf" || !bytes.HasPrefix(pdfFile.Data, []byte("%PDF-1.4")) {
		t.Fatalf("bad PDF output: %#v", pdfFile)
	}
	zipFile, e := exporter.TicketsFile(ctx, f.customer, nil, models.TicketFilter{Page: 1, PageSize: 20}, "zip", "tickets")
	if e != nil {
		t.Fatal(e)
	}
	if zipFile.ContentType != "application/zip" {
		t.Fatalf("bad ZIP type: %s", zipFile.ContentType)
	}
	reader, e := zip.NewReader(bytes.NewReader(zipFile.Data), int64(len(zipFile.Data)))
	if e != nil {
		t.Fatal(e)
	}
	if len(reader.File) != 2 || reader.File[0].Name != "tickets.csv" || reader.File[1].Name != "tickets.pdf" {
		t.Fatalf("wrong ZIP contents: %#v", reader.File)
	}
	_ = ticket
}

func TestExportFilenameFormatAndSizeLimits(t *testing.T) {
	f := newTicketFixture(t)
	ctx := context.Background()
	exporter := ExportService{Tickets: f.s}
	for _, name := range []string{"../outside", "foo/bar", "a b", "name.csv", ""} {
		if name == "" {
			continue
		}
		if _, e := exporter.TicketsFile(ctx, f.customer, nil, models.TicketFilter{Page: 1, PageSize: 20}, "csv", name); e != ErrExportName {
			t.Fatalf("unsafe name accepted %q: %v", name, e)
		}
	}
	if _, e := exporter.TicketsFile(ctx, f.customer, nil, models.TicketFilter{Page: 1, PageSize: 20}, "exe", "safe"); e != ErrExportFormat {
		t.Fatalf("unsupported format accepted: %v", e)
	}
	if _, e := ticketCSV([]models.Ticket{{Title: strings.Repeat("x", MaxExportBytes+10)}}); e != ErrExportTooLarge {
		t.Fatalf("CSV byte limit did not apply: %v", e)
	}
	tooMany := fakeExportData{total: MaxExportRows + 1}
	bounded := ExportService{Tickets: tooMany}
	if _, e := bounded.TicketsFile(ctx, f.customer, nil, models.TicketFilter{Page: 1, PageSize: 20}, "csv", "bounded"); e != ErrExportTooLarge {
		t.Fatalf("row limit did not apply: %v", e)
	}
}

type fakeExportData struct{ total int }

func (f fakeExportData) List(_ context.Context, _ models.User, _ *int64, q models.TicketFilter) (models.TicketPage, error) {
	return models.TicketPage{Items: []models.Ticket{}, Page: q.Page, PageSize: q.PageSize, Total: f.total}, nil
}
func (f fakeExportData) MonthlySummary(context.Context, models.User, *int64, string) ([]models.AgentMonthlySummary, error) {
	return nil, nil
}

func TestMonthlyAgentSummaryAndRoleVisibility(t *testing.T) {
	f := newTicketFixture(t)
	ctx := context.Background()
	open := f.create(f.customer, f.org1, fixtureTicket("Opened this month", "medium", "support"))
	if e := f.s.Assign(ctx, f.agent, open.ID, &f.agent.ID); e != nil {
		t.Fatal(e)
	}
	closed := f.create(f.otherCustomer, f.org1, fixtureTicket("Closed this month", "high", "support"))
	if e := f.s.Assign(ctx, f.agent, closed.ID, &f.agent.ID); e != nil {
		t.Fatal(e)
	}
	if e := f.s.ChangeStatus(ctx, f.agent, closed.ID, "closed"); e != nil {
		t.Fatal(e)
	}
	other := f.create(f.otherAgent, f.org2, fixtureTicket("Another org", "high", "support"))
	if e := f.s.Assign(ctx, f.otherAgent, other.ID, &f.otherAgent.ID); e != nil {
		t.Fatal(e)
	}
	if e := f.s.ChangeStatus(ctx, f.otherAgent, other.ID, "closed"); e != nil {
		t.Fatal(e)
	}
	month := time.Now().UTC().Format("2006-01")
	rows, e := f.s.MonthlySummary(ctx, f.agent, nil, month)
	if e != nil {
		t.Fatal(e)
	}
	if len(rows) != 1 || rows[0].AgentID != f.agent.ID || rows[0].Opened != 2 || rows[0].Closed != 1 {
		t.Fatalf("wrong org monthly summary: %#v", rows)
	}
	customerRows, e := f.s.MonthlySummary(ctx, f.customer, nil, month)
	if e != nil {
		t.Fatal(e)
	}
	if len(customerRows) != 1 || customerRows[0].Opened != 1 || customerRows[0].Closed != 0 {
		t.Fatalf("customer report exposed other tickets: %#v", customerRows)
	}
	globalRows, e := f.s.MonthlySummary(ctx, f.root, nil, month)
	if e != nil {
		t.Fatal(e)
	}
	if len(globalRows) != 2 {
		t.Fatalf("global report did not include all organizations: %#v", globalRows)
	}
	if _, e = f.s.MonthlySummary(ctx, f.agent, &f.org2, month); e != repositories.ErrNotFound {
		t.Fatalf("cross-org report access not hidden: %v", e)
	}
	if _, e = f.s.MonthlySummary(ctx, f.agent, nil, "2026-13"); e != ErrInvalidTicket {
		t.Fatalf("invalid month accepted: %v", e)
	}
}

func TestExportCSVCellNeutralization(t *testing.T) {
	for _, v := range []string{"=SUM(A1)", "+1", "-1", "@cmd", "\t=cmd", "  =cmd"} {
		if got := safeCSVCell(v); !strings.HasPrefix(got, "'") {
			t.Errorf("cell %q not neutralized: %q", v, got)
		}
	}
	if safeCSVCell("ordinary") != "ordinary" {
		t.Fatal("ordinary cell changed")
	}
}

func TestExportReportsPDFAndCSVHaveExpectedHeaders(t *testing.T) {
	items := []models.AgentMonthlySummary{{AgentID: 7, Name: "Ana", Email: "ana@example.com", Opened: 3, Closed: 2}}
	pdf, e := summaryPDF(items, "2026-12")
	if e != nil || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatalf("bad monthly PDF: %v", e)
	}
	csvData, e := summaryCSV(items, "2026-12")
	if e != nil {
		t.Fatal(e)
	}
	r := csv.NewReader(bytes.NewReader(csvData))
	header, e := r.Read()
	if e != nil || header[0] != "month" || header[4] != "opened" {
		t.Fatalf("bad report CSV header: %#v %v", header, e)
	}
	if _, e = io.ReadAll(bytes.NewReader(pdf)); e != nil {
		t.Fatal(e)
	}
}
