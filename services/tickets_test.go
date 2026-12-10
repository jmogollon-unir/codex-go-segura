package services

import (
	"context"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
	"ticketflow/models"
	"ticketflow/repositories"
)

type ticketFixture struct {
	s                                                          TicketService
	root, customer, otherCustomer, agent, otherAgent, orgAdmin models.User
	org1, org2                                                 int64
}

func newTicketFixture(t *testing.T) ticketFixture {
	t.Helper()
	auth, m := testService(t)
	_ = m
	tr := repositories.Tickets{DB: auth.Repo.DB}
	if e := tr.Init(context.Background()); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if e := auth.BootstrapGlobalAdmin(ctx, "root@example.com", "Root", "GlobalPass8!"); e != nil {
		t.Fatal(e)
	}
	root, _, e := auth.Repo.Credential(ctx, "root@example.com")
	if e != nil {
		t.Fatal(e)
	}
	o1, e := auth.CreateOrganization(ctx, root, "Alpha")
	if e != nil {
		t.Fatal(e)
	}
	o2, e := auth.CreateOrganization(ctx, root, "Beta")
	if e != nil {
		t.Fatal(e)
	}
	makeUser := func(email, name string, org int64, role string) models.User {
		t.Helper()
		if _, e := auth.Register(ctx, email, name, "GoodPassword7!"); e != nil {
			t.Fatal(e)
		}
		var id int64
		if e := auth.Repo.DB.QueryRow(`SELECT id FROM users WHERE email=?`, email).Scan(&id); e != nil {
			t.Fatal(e)
		}
		if _, e := auth.Repo.DB.Exec(`UPDATE users SET organization_id=?,role=? WHERE id=?`, org, role, id); e != nil {
			t.Fatal(e)
		}
		u, _, e := auth.Repo.Credential(ctx, email)
		if e != nil {
			t.Fatal(e)
		}
		return u
	}
	return ticketFixture{s: TicketService{Tickets: tr, Auth: auth.Repo}, root: root, customer: makeUser("customer@example.com", "Customer", o1.ID, RoleCustomer), otherCustomer: makeUser("other@example.com", "Other", o1.ID, RoleCustomer), agent: makeUser("agent@example.com", "Agent", o1.ID, RoleSupportAgent), otherAgent: makeUser("agent2@example.com", "Agent2", o2.ID, RoleSupportAgent), orgAdmin: makeUser("orgadmin@example.com", "Org Admin", o1.ID, RoleOrganizationAdmin), org1: o1.ID, org2: o2.ID}
}
func fixtureTicket(title, priority, category string, tags ...string) models.Ticket {
	return models.Ticket{Title: title, Description: "Detailed description for " + title, Priority: priority, Category: category, Tags: tags}
}
func (t *ticketFixture) create(actor models.User, orgID int64, input models.Ticket) models.Ticket {
	tst := context.Background()
	out, e := t.s.Create(tst, actor, &orgID, input)
	if e != nil {
		panic(e)
	}
	return out
}

func TestTicketVisibilityAndOperationRoles(t *testing.T) {
	f := newTicketFixture(t)
	ctx := context.Background()
	mine := f.create(f.customer, f.org1, fixtureTicket("My issue", "medium", "access", "vpn"))
	theirs := f.create(f.otherCustomer, f.org1, fixtureTicket("Other issue", "low", "access"))
	otherOrg := f.create(f.otherAgent, f.org2, fixtureTicket("Beta issue", "high", "network"))
	got, e := f.s.Get(ctx, f.customer, mine.ID)
	if e != nil || got.ID != mine.ID {
		t.Fatalf("customer cannot read own ticket: %#v %v", got, e)
	}
	if _, e = f.s.Get(ctx, f.customer, theirs.ID); e != repositories.ErrNotFound {
		t.Fatalf("customer read another user's ticket: %v", e)
	}
	if _, e = f.s.Get(ctx, f.agent, mine.ID); e != nil {
		t.Fatalf("agent cannot read org ticket: %v", e)
	}
	if _, e = f.s.Get(ctx, f.agent, otherOrg.ID); e != repositories.ErrNotFound {
		t.Fatalf("cross org ticket not hidden: %v", e)
	}
	page, e := f.s.List(ctx, f.customer, nil, models.TicketFilter{Page: 1, PageSize: 20})
	if e != nil || page.Total != 1 || page.Items[0].ID != mine.ID {
		t.Fatalf("customer ticket list leaked rows: %#v %v", page, e)
	}
	if e = f.s.ChangeStatus(ctx, f.customer, mine.ID, "closed"); e != repositories.ErrNotFound {
		t.Fatalf("customer changed ticket state: %v", e)
	}
	if e = f.s.Delete(ctx, f.agent, mine.ID); e != repositories.ErrNotFound {
		t.Fatalf("agent deleted ticket: %v", e)
	}
	if e = f.s.Delete(ctx, f.orgAdmin, mine.ID); e != nil {
		t.Fatalf("organization admin could not delete: %v", e)
	}
}

func TestTicketFiltersSearchSortingAndPaginationAreValidated(t *testing.T) {
	f := newTicketFixture(t)
	ctx := context.Background()
	a := f.create(f.customer, f.org1, fixtureTicket("VPN cannot connect", "urgent", "access", "security", "vpn"))
	b := f.create(f.customer, f.org1, fixtureTicket("VPN setup guide", "low", "access", "docs"))
	c := f.create(f.customer, f.org1, fixtureTicket("Printer offline", "medium", "hardware", "printer"))
	if e := f.s.ChangeStatus(ctx, f.agent, a.ID, "in_progress"); e != nil {
		t.Fatal(e)
	}
	if e := f.s.Assign(ctx, f.agent, a.ID, &f.agent.ID); e != nil {
		t.Fatal(e)
	}
	from := time.Now().Add(-time.Hour)
	to := time.Now().Add(time.Hour)

	page, e := f.s.List(ctx, f.agent, &f.org1, models.TicketFilter{Query: "VPN", Status: "in_progress", Priority: "urgent", Category: "access", Tag: "security", AgentID: &f.agent.ID, From: &from, To: &to, Sort: "title", Dir: "asc", Page: 1, PageSize: 1})
	if e != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != a.ID {
		t.Fatalf("combined filters failed: %#v %v", page, e)
	}
	page, e = f.s.List(ctx, f.agent, nil, models.TicketFilter{Query: "' OR 1=1 --", Page: 1, PageSize: 20})
	if e != nil || page.Total != 0 {
		t.Fatalf("search query escaped parameterization: %#v %v", page, e)
	}
	for _, bad := range []models.TicketFilter{{Page: 1, PageSize: 101}, {Page: 1, PageSize: 20, Sort: "title; DROP TABLE tickets"}, {Page: 1, PageSize: 20, Dir: "sideways"}, {Page: 1, PageSize: 20, Status: "not-a-state"}, {Page: 1, PageSize: 20, Priority: "critical"}} {
		if _, e = f.s.List(ctx, f.agent, nil, bad); e != ErrInvalidTicket {
			t.Fatalf("invalid filter accepted: %#v => %v", bad, e)
		}
	}
	counts, e := f.s.StatusCounts(ctx, f.agent, nil)
	if e != nil || counts["in_progress"] != 1 || counts["open"] != 2 {
		t.Fatalf("status counts incorrect: %#v %v", counts, e)
	}
	if a.ID == b.ID || b.ID == c.ID {
		t.Fatal("ticket IDs are not unique")
	}
}

func TestTicketValidationAssignmentAndStateUpdates(t *testing.T) {
	f := newTicketFixture(t)
	ctx := context.Background()
	for _, bad := range []models.Ticket{{Title: "", Description: "x", Priority: "low", Category: "x"}, {Title: strings.Repeat("a", 201), Description: "x", Priority: "low", Category: "x"}, {Title: "x", Description: "y", Priority: "p0", Category: "x"}, {Title: "x", Description: "y", Priority: "low", Category: "x", Tags: []string{"bad tag"}}} {
		if _, e := f.s.Create(ctx, f.customer, nil, bad); e != ErrInvalidTicket {
			t.Fatalf("invalid ticket accepted: %v", e)
		}
	}
	ticket := f.create(f.customer, f.org1, fixtureTicket("Issue", "low", "general"))
	if e := f.s.Assign(ctx, f.agent, ticket.ID, &f.otherAgent.ID); e != repositories.ErrNotFound {
		t.Fatalf("cross org agent assignment accepted: %v", e)
	}
	if e := f.s.Assign(ctx, f.agent, ticket.ID, &f.agent.ID); e != nil {
		t.Fatal(e)
	}
	if e := f.s.ChangeStatus(ctx, f.agent, ticket.ID, "resolved"); e != nil {
		t.Fatal(e)
	}
	if _, e := f.s.Update(ctx, f.customer, ticket.ID, fixtureTicket("Updated", "medium", "general")); e != repositories.ErrNotFound {
		t.Fatalf("customer updated a non-open ticket: %v", e)
	}
	if _, e := f.s.Create(ctx, f.customer, &f.org2, fixtureTicket("Wrong org", "low", "x")); e != repositories.ErrNotFound {
		t.Fatalf("customer created ticket in another org: %v", e)
	}
	globalTicket, e := f.s.Create(ctx, f.root, &f.org2, fixtureTicket("Global ticket", "high", "ops"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.Get(ctx, f.root, globalTicket.ID); e != nil {
		t.Fatal(e)
	}
}

func TestTicketDateAndTagFilters(t *testing.T) {
	f := newTicketFixture(t)
	ctx := context.Background()
	t1 := f.create(f.customer, f.org1, fixtureTicket("Date test", "medium", "access", "A_Tag"))
	from := t1.CreatedAt.Add(-time.Millisecond)
	to := t1.CreatedAt.Add(time.Millisecond)
	page, e := f.s.List(ctx, f.agent, nil, models.TicketFilter{Tag: "a_tag", From: &from, To: &to, Page: 1, PageSize: 10})
	if e != nil || page.Total != 1 {
		t.Fatalf("date/tag filter failed: %#v %v", page, e)
	}
	if _, e = ParseTicketDate("not-a-date", false); e == nil {
		t.Fatal("invalid date accepted")
	}
}
