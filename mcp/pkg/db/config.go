package db

import (
	"database/sql"
	"errors"
	"time"
)

var ErrNoHostDefined = errors.New("no host defined")
var ErrNoUserDefined = errors.New("no user defined")
var ErrNoDatabaseNameDefined = errors.New("no database name defined")
var ErrNoPortDefined = errors.New("no port defined")
var ErrNoDatabaseFileDefined = errors.New("no database file defined")

type Config struct {
	DSN             string      `yaml:"dsn" json:"dsn"`
	Host            string      `yaml:"host" json:"host"`
	User            string      `yaml:"user" json:"user"`
	Password        string      `yaml:"password" json:"password"`
	DatabaseName    string      `yaml:"database_name" json:"database_name"`
	Port            int         `yaml:"port" json:"port"`
	ParseTime       bool        `yaml:"parse_time" json:"parse_time"`
	MultiStatements bool        `yaml:"multi_statements" json:"multi_statements"`
	TLS             string      `yaml:"tls" json:"tls"`
	TLSCAFile       string      `yaml:"tls_ca_file" json:"tls_ca_file"`
	DialectType     DialectType `yaml:"dialect_type" json:"dialect_type"`

	// Embedded dialect settings.
	Path        string        `yaml:"path" json:"path"`
	CommitName  string        `yaml:"commit_name" json:"commit_name"`
	CommitEmail string        `yaml:"commit_email" json:"commit_email"`
	BusyTimeout time.Duration `yaml:"busy_timeout" json:"busy_timeout"`

	// embeddedDB is the shared handle opened by PrepareDatabase for
	// EmbeddedDialect dialects.
	embeddedDB *sql.DB
}

// Clone returns a copy of the Config without sharing any opened embedded
// database handle.
func (c Config) Clone() Config {
	c.embeddedDB = nil
	return c
}

// Validate checks that the Config has what its dialect needs to connect.
func (c *Config) Validate() error {
	dialect, err := NewDialect(c.DialectType)
	if err != nil {
		return err
	}
	if v, ok := dialect.(ConfigValidator); ok {
		return v.ValidateConfig(*c)
	}
	if c.DSN != "" {
		return nil
	}
	if c.Host == "" {
		return ErrNoHostDefined
	}
	if c.User == "" {
		return ErrNoUserDefined
	}
	if c.Port == 0 {
		return ErrNoPortDefined
	}
	return nil
}
