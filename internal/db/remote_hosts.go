package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// RemoteHost stores an SSH target running (or able to run) a remote LiteCode instance.
type RemoteHost struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Host         string    `json:"host"`
	Port         int       `json:"port"`
	User         string    `json:"user"`
	IdentityFile string    `json:"identity_file"`
	RemotePort   int       `json:"remote_port"`
	RemoteToken  string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}

func (s *Store) scanRemoteHost(row interface{ Scan(dest ...any) error }) (RemoteHost, error) {
	var h RemoteHost
	var encTok string
	if err := row.Scan(
		&h.ID,
		&h.Name,
		&h.Host,
		&h.Port,
		&h.User,
		&h.IdentityFile,
		&h.RemotePort,
		&encTok,
		&h.CreatedAt,
	); err != nil {
		return RemoteHost{}, err
	}
	if encTok != "" {
		dec, err := s.decrypt(encTok)
		if err != nil {
			return RemoteHost{}, fmt.Errorf("decrypt remote host token: %w", err)
		}
		h.RemoteToken = dec
	}
	return h, nil
}

func (s *Store) CreateRemoteHost(ctx context.Context, h RemoteHost) (RemoteHost, error) {
	encTok := ""
	if h.RemoteToken != "" {
		var err error
		encTok, err = s.encrypt(h.RemoteToken)
		if err != nil {
			return RemoteHost{}, fmt.Errorf("encrypt remote host token: %w", err)
		}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO remote_hosts (id, name, host, port, user, identity_file, remote_port, remote_token)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		h.ID, h.Name, h.Host, h.Port, h.User, h.IdentityFile, h.RemotePort, encTok,
	)
	if err != nil {
		return RemoteHost{}, fmt.Errorf("insert remote host: %w", err)
	}
	return s.GetRemoteHost(ctx, h.ID)
}

func (s *Store) ListRemoteHosts(ctx context.Context) ([]RemoteHost, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, host, port, user, identity_file, remote_port, remote_token, created_at
		 FROM remote_hosts ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list remote hosts: %w", err)
	}
	defer rows.Close()

	out := make([]RemoteHost, 0)
	for rows.Next() {
		h, err := s.scanRemoteHost(rows)
		if err != nil {
			return nil, fmt.Errorf("scan remote host: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) GetRemoteHost(ctx context.Context, id string) (RemoteHost, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, host, port, user, identity_file, remote_port, remote_token, created_at
		 FROM remote_hosts WHERE id = ?`,
		id,
	)
	h, err := s.scanRemoteHost(row)
	if errors.Is(err, sql.ErrNoRows) {
		return RemoteHost{}, ErrNotFound
	}
	if err != nil {
		return RemoteHost{}, fmt.Errorf("get remote host: %w", err)
	}
	return h, nil
}

func (s *Store) UpdateRemoteHost(ctx context.Context, h RemoteHost) (RemoteHost, error) {
	encTok := ""
	if h.RemoteToken != "" {
		var err error
		encTok, err = s.encrypt(h.RemoteToken)
		if err != nil {
			return RemoteHost{}, fmt.Errorf("encrypt remote host token: %w", err)
		}
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE remote_hosts
		 SET name = ?, host = ?, port = ?, user = ?, identity_file = ?, remote_port = ?, remote_token = ?
		 WHERE id = ?`,
		h.Name, h.Host, h.Port, h.User, h.IdentityFile, h.RemotePort, encTok, h.ID,
	)
	if err != nil {
		return RemoteHost{}, fmt.Errorf("update remote host: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return RemoteHost{}, ErrNotFound
	}
	return s.GetRemoteHost(ctx, h.ID)
}

func (s *Store) DeleteRemoteHost(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM remote_hosts WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete remote host: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
