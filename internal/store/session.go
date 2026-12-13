package store

import (
	"database/sql"
	"errors"
	"time"
)

// Session is relay-side metadata for an interactive terminal.
// Output stays on the agent.
type Session struct {
	ID         string
	Machine    string
	Command    string
	Status     string
	ExitCode   *int
	Error      string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	FinishedAt *time.Time
}

// CreateSession records a new terminal.
func (s *Store) CreateSession(id, machine, command string) error {
	if len(command) > 1024 {
		command = command[:1024] + "…"
	}
	n := nowMS()
	_, err := s.db.Exec(
		`INSERT INTO sessions (id, machine_name, command, status, created_at, updated_at) VALUES (?, ?, ?, 'running', ?, ?)`,
		id, machine, command, n, n,
	)
	return err
}

// UpdateSession writes status metadata.
func (s *Store) UpdateSession(id, status string, exitCode *int, errMsg string) error {
	var exit any
	if exitCode != nil {
		exit = *exitCode
	}
	n := nowMS()
	var finished any
	switch status {
	case "exited", "failed", "killed":
		finished = n
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var curStatus string
	var curFinished sql.NullInt64
	err = tx.QueryRow(`SELECT status, finished_at FROM sessions WHERE id = ?`, id).Scan(&curStatus, &curFinished)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if (curFinished.Valid && status == "running") || (curStatus == "killed" && status == "failed") {
		return nil
	}
	if _, err := tx.Exec(
		`UPDATE sessions SET status = ?, exit_code = ?, error = ?, updated_at = ?, finished_at = COALESCE(?, finished_at) WHERE id = ?`,
		status, exit, errMsg, n, finished, id,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// GetSession loads one terminal record.
func (s *Store) GetSession(id string) (Session, error) {
	row := s.db.QueryRow(
		`SELECT id, machine_name, command, status, exit_code, error, created_at, updated_at, finished_at FROM sessions WHERE id = ?`,
		id,
	)
	sess, err := scanSession(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	return sess, err
}

// ListSessions returns terminals, optionally for one machine, newest first.
func (s *Store) ListSessions(machine string) ([]Session, error) {
	rows, err := s.db.Query(
		`SELECT id, machine_name, command, status, exit_code, error, created_at, updated_at, finished_at
		 FROM sessions WHERE (? = '' OR machine_name = ?) ORDER BY created_at DESC LIMIT 100`,
		machine, machine,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		sess, err := scanSession(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func scanSession(scan func(dest ...any) error) (Session, error) {
	var sess Session
	var created, updated int64
	var exit, finished sql.NullInt64
	err := scan(&sess.ID, &sess.Machine, &sess.Command, &sess.Status, &exit, &sess.Error, &created, &updated, &finished)
	if err != nil {
		return Session{}, err
	}
	sess.CreatedAt = time.UnixMilli(created)
	sess.UpdatedAt = time.UnixMilli(updated)
	if exit.Valid {
		code := int(exit.Int64)
		sess.ExitCode = &code
	}
	sess.FinishedAt = timePtr(finished)
	return sess, nil
}
