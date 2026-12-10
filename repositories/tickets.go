package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"ticketflow/models"
)

type Tickets struct{ DB *sql.DB }

func (r Tickets) Init(ctx context.Context) error {
	_, e := r.DB.ExecContext(ctx, `PRAGMA foreign_keys=ON;
CREATE TABLE IF NOT EXISTS tickets (id INTEGER PRIMARY KEY AUTOINCREMENT, organization_id INTEGER NOT NULL REFERENCES organizations(id), title TEXT NOT NULL, description TEXT NOT NULL, priority TEXT NOT NULL, status TEXT NOT NULL, category TEXT NOT NULL, created_by INTEGER NOT NULL REFERENCES users(id), assigned_agent_id INTEGER REFERENCES users(id), created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS tickets_org_status_idx ON tickets(organization_id,status);
CREATE INDEX IF NOT EXISTS tickets_created_idx ON tickets(created_at);
CREATE TABLE IF NOT EXISTS ticket_tags (ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE, tag TEXT NOT NULL, PRIMARY KEY(ticket_id,tag));
CREATE TABLE IF NOT EXISTS ticket_status_events (id INTEGER PRIMARY KEY AUTOINCREMENT,ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,organization_id INTEGER NOT NULL REFERENCES organizations(id),status TEXT NOT NULL,assigned_agent_id INTEGER REFERENCES users(id),changed_at INTEGER NOT NULL);`)
	return e
}
func (r Tickets) Create(ctx context.Context, t models.Ticket) (models.Ticket, error) {
	tx, e := r.DB.BeginTx(ctx, nil)
	if e != nil {
		return t, e
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	res, e := tx.ExecContext(ctx, `INSERT INTO tickets(organization_id,title,description,priority,status,category,created_by,assigned_agent_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, t.OrganizationID, t.Title, t.Description, t.Priority, t.Status, t.Category, t.CreatedBy, t.AssignedAgentID, now.UnixNano(), now.UnixNano())
	if e != nil {
		return t, e
	}
	t.ID, e = res.LastInsertId()
	if e != nil {
		return t, e
	}
	t.CreatedAt = now
	t.UpdatedAt = now
	for _, tag := range t.Tags {
		if _, e = tx.ExecContext(ctx, `INSERT INTO ticket_tags(ticket_id,tag) VALUES(?,?)`, t.ID, tag); e != nil {
			return t, e
		}
	}
	if e = tx.Commit(); e != nil {
		return t, e
	}
	return t, nil
}
func (r Tickets) Get(ctx context.Context, id int64) (models.Ticket, error) {
	t, e := scanTicket(r.DB.QueryRowContext(ctx, `SELECT id,organization_id,title,description,priority,status,category,created_by,assigned_agent_id,created_at,updated_at FROM tickets WHERE id=?`, id))
	if errors.Is(e, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if e != nil {
		return t, e
	}
	t.Tags, e = r.tags(ctx, id)
	return t, e
}
func (r Tickets) tags(ctx context.Context, id int64) ([]string, error) {
	rows, e := r.DB.QueryContext(ctx, `SELECT tag FROM ticket_tags WHERE ticket_id=? ORDER BY tag`, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var tag string
		if e = rows.Scan(&tag); e != nil {
			return nil, e
		}
		out = append(out, tag)
	}
	return out, rows.Err()
}
func (r Tickets) UpdateContent(ctx context.Context, id int64, title, description, priority, category string, tags []string) error {
	tx, e := r.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, `UPDATE tickets SET title=?,description=?,priority=?,category=?,updated_at=? WHERE id=?`, title, description, priority, category, time.Now().UTC().UnixNano(), id)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM ticket_tags WHERE ticket_id=?`, id); e != nil {
		return e
	}
	for _, tag := range tags {
		if _, e = tx.ExecContext(ctx, `INSERT INTO ticket_tags(ticket_id,tag) VALUES(?,?)`, id, tag); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (r Tickets) SetStatus(ctx context.Context, id int64, status string) error {
	tx, e := r.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var current string
	var assigned sql.NullInt64
	var orgID int64
	if e = tx.QueryRowContext(ctx, `SELECT status,assigned_agent_id,organization_id FROM tickets WHERE id=?`, id).Scan(&current, &assigned, &orgID); errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	} else if e != nil {
		return e
	}
	now := time.Now().UTC().UnixNano()
	res, e := tx.ExecContext(ctx, `UPDATE tickets SET status=?,updated_at=? WHERE id=?`, status, now, id)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	if current != status && status == "closed" && assigned.Valid {
		if _, e = tx.ExecContext(ctx, `INSERT INTO ticket_status_events(ticket_id,organization_id,status,assigned_agent_id,changed_at) VALUES(?,?,'closed',?,?)`, id, orgID, assigned.Int64, now); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (r Tickets) Assign(ctx context.Context, id int64, agentID *int64) error {
	res, e := r.DB.ExecContext(ctx, `UPDATE tickets SET assigned_agent_id=?,updated_at=? WHERE id=?`, agentID, time.Now().UTC().UnixNano(), id)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
func (r Tickets) Delete(ctx context.Context, id int64) error {
	res, e := r.DB.ExecContext(ctx, `DELETE FROM tickets WHERE id=?`, id)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
func (r Tickets) List(ctx context.Context, f models.TicketFilter, orgID *int64, creatorID *int64) (models.TicketPage, error) {
	where, args := ticketWhere(f, orgID, creatorID)
	var total int
	if e := r.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM tickets t WHERE `+where, args...).Scan(&total); e != nil {
		return models.TicketPage{}, e
	}
	cols := map[string]string{"id": "t.id", "title": "t.title", "description": "t.description", "priority": "t.priority", "status": "t.status", "category": "t.category", "created_by": "t.created_by", "assigned_agent_id": "t.assigned_agent_id", "created_at": "t.created_at", "updated_at": "t.updated_at", "organization_id": "t.organization_id"}
	sort := cols[f.Sort]
	if sort == "" {
		sort = cols["created_at"]
	}
	dir := "ASC"
	if f.Dir == "desc" {
		dir = "DESC"
	}
	q := fmt.Sprintf(`SELECT t.id,t.organization_id,t.title,t.description,t.priority,t.status,t.category,t.created_by,t.assigned_agent_id,t.created_at,t.updated_at FROM tickets t WHERE %s ORDER BY %s %s,t.id DESC LIMIT ? OFFSET ?`, where, sort, dir)
	listArgs := append(append([]any{}, args...), f.PageSize, (f.Page-1)*f.PageSize)
	rows, e := r.DB.QueryContext(ctx, q, listArgs...)
	if e != nil {
		return models.TicketPage{}, e
	}
	out := models.TicketPage{Items: []models.Ticket{}, Page: f.Page, PageSize: f.PageSize, Total: total}
	for rows.Next() {
		t, e := scanTicket(rows)
		if e != nil {
			_ = rows.Close()
			return out, e
		}
		out.Items = append(out.Items, t)
	}
	if e = rows.Err(); e != nil {
		_ = rows.Close()
		return out, e
	}
	if e = rows.Close(); e != nil {
		return out, e
	}
	for i := range out.Items {
		out.Items[i].Tags, e = r.tags(ctx, out.Items[i].ID)
		if e != nil {
			return out, e
		}
	}
	return out, nil
}
func (r Tickets) Counts(ctx context.Context, orgID *int64, creatorID *int64) (map[string]int, error) {
	where, args := ticketWhere(models.TicketFilter{}, orgID, creatorID)
	rows, e := r.DB.QueryContext(ctx, `SELECT t.status,COUNT(*) FROM tickets t WHERE `+where+` GROUP BY t.status`, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]int{"open": 0, "in_progress": 0, "on_hold": 0, "resolved": 0, "closed": 0}
	for rows.Next() {
		var status string
		var n int
		if e = rows.Scan(&status, &n); e != nil {
			return nil, e
		}
		out[status] = n
	}
	return out, rows.Err()
}

func (r Tickets) MonthlySummary(ctx context.Context, start, end time.Time, orgID, creatorID *int64) ([]models.AgentMonthlySummary, error) {
	openedWhere := []string{"assigned_agent_id IS NOT NULL", "created_at>=?", "created_at<?"}
	openedArgs := []any{start.UTC().UnixNano(), end.UTC().UnixNano()}
	closedWhere := []string{"e.assigned_agent_id IS NOT NULL", "e.status='closed'", "e.changed_at>=?", "e.changed_at<?"}
	closedArgs := []any{start.UTC().UnixNano(), end.UTC().UnixNano()}
	if orgID != nil {
		openedWhere = append(openedWhere, "organization_id=?")
		openedArgs = append(openedArgs, *orgID)
		closedWhere = append(closedWhere, "e.organization_id=?")
		closedArgs = append(closedArgs, *orgID)
	}
	if creatorID != nil {
		openedWhere = append(openedWhere, "created_by=?")
		openedArgs = append(openedArgs, *creatorID)
		closedWhere = append(closedWhere, "t.created_by=?")
		closedArgs = append(closedArgs, *creatorID)
	}
	args := append(openedArgs, closedArgs...)
	q := `WITH activity AS (SELECT assigned_agent_id AS agent_id,COUNT(*) AS opened,0 AS closed FROM tickets WHERE ` + strings.Join(openedWhere, " AND ") + ` GROUP BY assigned_agent_id UNION ALL SELECT e.assigned_agent_id AS agent_id,0 AS opened,COUNT(DISTINCT e.ticket_id) AS closed FROM ticket_status_events e JOIN tickets t ON t.id=e.ticket_id WHERE ` + strings.Join(closedWhere, " AND ") + ` GROUP BY e.assigned_agent_id) SELECT u.id,u.email,u.name,SUM(activity.opened),SUM(activity.closed) FROM activity JOIN users u ON u.id=activity.agent_id GROUP BY u.id,u.email,u.name ORDER BY u.name,u.id`
	rows, e := r.DB.QueryContext(ctx, q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []models.AgentMonthlySummary{}
	for rows.Next() {
		var item models.AgentMonthlySummary
		if e = rows.Scan(&item.AgentID, &item.Email, &item.Name, &item.Opened, &item.Closed); e != nil {
			return nil, e
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
func ticketWhere(f models.TicketFilter, orgID *int64, creatorID *int64) (string, []any) {
	clauses := []string{"1=1"}
	args := []any{}
	if orgID != nil {
		clauses = append(clauses, "t.organization_id=?")
		args = append(args, *orgID)
	}
	if creatorID != nil {
		clauses = append(clauses, "t.created_by=?")
		args = append(args, *creatorID)
	}
	if f.Query != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query)
		clauses = append(clauses, `(t.title LIKE ? ESCAPE '\' OR t.description LIKE ? ESCAPE '\')`)
		pattern := "%" + escaped + "%"
		args = append(args, pattern, pattern)
	}
	if f.Status != "" {
		clauses = append(clauses, "t.status=?")
		args = append(args, f.Status)
	}
	if f.Priority != "" {
		clauses = append(clauses, "t.priority=?")
		args = append(args, f.Priority)
	}
	if f.Category != "" {
		clauses = append(clauses, "t.category=?")
		args = append(args, f.Category)
	}
	if f.Tag != "" {
		clauses = append(clauses, `EXISTS (SELECT 1 FROM ticket_tags tt WHERE tt.ticket_id=t.id AND tt.tag=?)`)
		args = append(args, f.Tag)
	}
	if f.AgentID != nil {
		clauses = append(clauses, "t.assigned_agent_id=?")
		args = append(args, *f.AgentID)
	}
	if f.From != nil {
		clauses = append(clauses, "t.created_at>=?")
		args = append(args, f.From.UTC().UnixNano())
	}
	if f.To != nil {
		clauses = append(clauses, "t.created_at<?")
		args = append(args, f.To.UTC().UnixNano())
	}
	return strings.Join(clauses, " AND "), args
}
func scanTicket(row interface{ Scan(...any) error }) (models.Ticket, error) {
	var t models.Ticket
	var assigned sql.NullInt64
	var created, updated int64
	e := row.Scan(&t.ID, &t.OrganizationID, &t.Title, &t.Description, &t.Priority, &t.Status, &t.Category, &t.CreatedBy, &assigned, &created, &updated)
	t.CreatedAt = time.Unix(0, created).UTC()
	t.UpdatedAt = time.Unix(0, updated).UTC()
	if assigned.Valid {
		t.AssignedAgentID = &assigned.Int64
	}
	return t, e
}
