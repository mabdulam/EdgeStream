package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	_ "github.com/lib/pq"
)

type Database struct {
	conn *sql.DB
}

type Metadata struct {
	ID              string
	MediaID         string
	Title           string
	Description     string
	DurationSeconds int64
	Format          string
	Tags            map[string]string
	SizeBytes       int64
	ContentType     string
	CreatedAt       time.Time
}

func NewDatabase(connStr string) (*Database, error) {
	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Test connection
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	// Set connection pool settings
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)

	return &Database{conn: db}, nil
}

func (d *Database) Close() error {
	return d.conn.Close()
}

func (d *Database) InitSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS metadata (
		id VARCHAR(255) PRIMARY KEY,
		media_id VARCHAR(255) NOT NULL,
		title TEXT NOT NULL,
		description TEXT,
		duration_seconds BIGINT,
		format VARCHAR(50),
		tags JSONB,
		size_bytes BIGINT,
		content_type VARCHAR(100),
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);

	CREATE INDEX IF NOT EXISTS idx_media_id ON metadata(media_id);
	CREATE INDEX IF NOT EXISTS idx_created_at ON metadata(created_at);
	CREATE INDEX IF NOT EXISTS idx_tags ON metadata USING GIN(tags);
	`

	_, err := d.conn.Exec(schema)
	if err != nil {
		return fmt.Errorf("failed to create schema: %w", err)
	}

	return nil
}

func (d *Database) InsertMetadata(m *Metadata) error {
	tagsJSON, err := json.Marshal(m.Tags)
	if err != nil {
		return fmt.Errorf("failed to marshal tags: %w", err)
	}

	query := `
		INSERT INTO metadata (id, media_id, title, description, duration_seconds, format, tags, size_bytes, content_type, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`

	_, err = d.conn.Exec(query,
		m.ID,
		m.MediaID,
		m.Title,
		m.Description,
		m.DurationSeconds,
		m.Format,
		tagsJSON,
		m.SizeBytes,
		m.ContentType,
		time.Now(),
	)

	if err != nil {
		return fmt.Errorf("failed to insert metadata: %w", err)
	}

	return nil
}

func (d *Database) GetMetadataByID(id string) (*Metadata, error) {
	query := `
		SELECT id, media_id, title, description, duration_seconds, format, tags, size_bytes, content_type, created_at
		FROM metadata
		WHERE id = $1
	`

	var m Metadata
	var tagsJSON []byte

	err := d.conn.QueryRow(query, id).Scan(
		&m.ID,
		&m.MediaID,
		&m.Title,
		&m.Description,
		&m.DurationSeconds,
		&m.Format,
		&tagsJSON,
		&m.SizeBytes,
		&m.ContentType,
		&m.CreatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("metadata not found: %s", id)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to get metadata: %w", err)
	}

	// Unmarshal tags
	if len(tagsJSON) > 0 {
		if err := json.Unmarshal(tagsJSON, &m.Tags); err != nil {
			return nil, fmt.Errorf("failed to unmarshal tags: %w", err)
		}
	}

	return &m, nil
}

func (d *Database) BatchInsertMetadata(metadataList []*Metadata) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO metadata (id, media_id, title, description, duration_seconds, format, tags, size_bytes, content_type, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer stmt.Close()

	for _, m := range metadataList {
		tagsJSON, err := json.Marshal(m.Tags)
		if err != nil {
			return fmt.Errorf("failed to marshal tags: %w", err)
		}

		_, err = stmt.Exec(
			m.ID,
			m.MediaID,
			m.Title,
			m.Description,
			m.DurationSeconds,
			m.Format,
			tagsJSON,
			m.SizeBytes,
			m.ContentType,
			time.Now(),
		)

		if err != nil {
			return fmt.Errorf("failed to insert metadata: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

func (d *Database) HealthCheck() error {
	return d.conn.Ping()
}
