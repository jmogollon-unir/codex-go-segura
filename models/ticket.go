package models

import "time"

type Ticket struct {
	ID              int64     `json:"id"`
	OrganizationID  int64     `json:"organization_id"`
	Title           string    `json:"title"`
	Description     string    `json:"description"`
	Priority        string    `json:"priority"`
	Status          string    `json:"status"`
	Category        string    `json:"category"`
	Tags            []string  `json:"tags"`
	CreatedBy       int64     `json:"created_by"`
	AssignedAgentID *int64    `json:"assigned_agent_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type TicketFilter struct {
	Query, Status, Priority, Category, Tag string
	AgentID                                *int64
	From, To                               *time.Time
	Sort, Dir                              string
	Page, PageSize                         int
}

type TicketPage struct {
	Items    []Ticket `json:"items"`
	Page     int      `json:"page"`
	PageSize int      `json:"page_size"`
	Total    int      `json:"total"`
}

type AgentMonthlySummary struct {
	AgentID int64  `json:"agent_id"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	Opened  int    `json:"opened"`
	Closed  int    `json:"closed"`
}
