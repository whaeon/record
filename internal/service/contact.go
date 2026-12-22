package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/whaeon/record/internal/model"
)

var (
	ErrInvalidContact  = errors.New("invalid contact message")
	ErrContactNotFound = errors.New("contact message not found")
)

var contactCategories = map[string]bool{
	"suggestion": true,
	"bug":        true,
	"data":       true,
	"other":      true,
}

var contactStatuses = map[string]bool{
	"new":      true,
	"read":     true,
	"resolved": true,
}

type ContactInput struct {
	UserID   int64
	Username string
	Name     string
	Contact  string
	Category string
	Content  string
}

type ContactFilter struct {
	Status string
	Query  string
	Limit  int
}

type ContactService struct {
	db *sql.DB
}

func NewContactService(database *sql.DB) *ContactService {
	return &ContactService{db: database}
}

func (s *ContactService) Create(ctx context.Context, in ContactInput) (*model.ContactMessage, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidContact
	}
	content := strings.TrimSpace(in.Content)
	if content == "" || utf8.RuneCountInString(content) > 2000 {
		return nil, fmt.Errorf("%w: content must be 1..2000 characters", ErrInvalidContact)
	}
	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = "other"
	}
	if !contactCategories[category] {
		return nil, fmt.Errorf("%w: category is invalid", ErrInvalidContact)
	}
	name := strings.TrimSpace(in.Name)
	contact := strings.TrimSpace(in.Contact)
	username := strings.TrimSpace(in.Username)
	if utf8.RuneCountInString(name) > 80 || utf8.RuneCountInString(contact) > 120 || utf8.RuneCountInString(username) > 100 {
		return nil, fmt.Errorf("%w: field too long", ErrInvalidContact)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var msg model.ContactMessage
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`INSERT INTO public.contact_messages
		 (user_id, username, name, contact, category, content, status, admin_note, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, 'new', '', $7, $7)
		 RETURNING id, user_id, username, name, contact, category, content, status, admin_note, created_at, updated_at`,
		in.UserID, username, name, contact, category, content, now,
	).Scan(&msg.ID, &msg.UserID, &msg.Username, &msg.Name, &msg.Contact, &msg.Category,
		&msg.Content, &msg.Status, &msg.AdminNote, &msg.CreatedAt, &msg.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &msg, nil
}

func (s *ContactService) List(ctx context.Context, filter ContactFilter) ([]model.ContactMessage, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidContact
	}
	status := strings.TrimSpace(filter.Status)
	if status != "" && !contactStatuses[status] {
		return nil, fmt.Errorf("%w: status is invalid", ErrInvalidContact)
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	query := strings.TrimSpace(filter.Query)
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT id, user_id, username, name, contact, category, content, status, admin_note, created_at, updated_at
		 FROM public.contact_messages
		 WHERE ($1 = '' OR status = $1)
		   AND ($2 = '' OR username ILIKE '%' || $2 || '%' OR name ILIKE '%' || $2 || '%'
		        OR contact ILIKE '%' || $2 || '%' OR content ILIKE '%' || $2 || '%'
		        OR admin_note ILIKE '%' || $2 || '%')
		 ORDER BY id DESC LIMIT $3`,
		status, query, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ContactMessage{}
	for rows.Next() {
		var msg model.ContactMessage
		if err := rows.Scan(&msg.ID, &msg.UserID, &msg.Username, &msg.Name, &msg.Contact,
			&msg.Category, &msg.Content, &msg.Status, &msg.AdminNote, &msg.CreatedAt, &msg.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, msg)
	}
	return out, rows.Err()
}

func (s *ContactService) Update(ctx context.Context, id int64, status, adminNote *string) (*model.ContactMessage, error) {
	if s == nil || s.db == nil || id <= 0 || (status == nil && adminNote == nil) {
		return nil, ErrInvalidContact
	}
	var msg model.ContactMessage
	err := userQ(ctx, s.db).QueryRowContext(ctx,
		`SELECT id, user_id, username, name, contact, category, content, status, admin_note, created_at, updated_at
		 FROM public.contact_messages WHERE id = $1`, id,
	).Scan(&msg.ID, &msg.UserID, &msg.Username, &msg.Name, &msg.Contact, &msg.Category,
		&msg.Content, &msg.Status, &msg.AdminNote, &msg.CreatedAt, &msg.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrContactNotFound
	}
	if err != nil {
		return nil, err
	}
	nextStatus := msg.Status
	if status != nil {
		nextStatus = strings.TrimSpace(*status)
		if !contactStatuses[nextStatus] {
			return nil, fmt.Errorf("%w: status is invalid", ErrInvalidContact)
		}
	}
	nextNote := msg.AdminNote
	if adminNote != nil {
		nextNote = strings.TrimSpace(*adminNote)
		if utf8.RuneCountInString(nextNote) > 2000 {
			return nil, fmt.Errorf("%w: admin_note too long", ErrInvalidContact)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	err = userQ(ctx, s.db).QueryRowContext(ctx,
		`UPDATE public.contact_messages
		 SET status = $1, admin_note = $2, updated_at = $3
		 WHERE id = $4
		 RETURNING id, user_id, username, name, contact, category, content, status, admin_note, created_at, updated_at`,
		nextStatus, nextNote, now, id,
	).Scan(&msg.ID, &msg.UserID, &msg.Username, &msg.Name, &msg.Contact, &msg.Category,
		&msg.Content, &msg.Status, &msg.AdminNote, &msg.CreatedAt, &msg.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &msg, nil
}

func (s *ContactService) Delete(ctx context.Context, id int64) error {
	if s == nil || s.db == nil || id <= 0 {
		return ErrInvalidContact
	}
	res, err := userQ(ctx, s.db).ExecContext(ctx, `DELETE FROM public.contact_messages WHERE id = $1`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrContactNotFound
	}
	return nil
}
