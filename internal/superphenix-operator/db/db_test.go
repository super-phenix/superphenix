package db

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"
)

func TestDSN(t *testing.T) {
	tests := []struct {
		name, host, port string
		wantHost, wantQ  string
	}{
		{"tcp", "localhost", "5432", "localhost:5432", ""},
		{"tcp no port", "db.local", "", "db.local", ""},
		{"ipv6", "::1", "5432", "[::1]:5432", ""},
		{"unix socket", "/var/run/postgresql", "5432", "", "host=%2Fvar%2Frun%2Fpostgresql&port=5432"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(dsn(tt.host, "u", `p w"d#`, "spx", tt.port))
			if err != nil {
				t.Fatalf("invalid DSN: %v", err)
			}
			if u.Host != tt.wantHost || u.RawQuery != tt.wantQ {
				t.Errorf("host=%q query=%q, want host=%q query=%q", u.Host, u.RawQuery, tt.wantHost, tt.wantQ)
			}
			if pw, _ := u.User.Password(); pw != `p w"d#` || u.Path != "/spx" {
				t.Errorf("credentials or path corrupted: %v", u)
			}
		})
	}
}

func TestHealthWithoutConnection(t *testing.T) {
	var c Client
	if err := c.Ping(t.Context()); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Ping() = %v, want ErrNotConnected", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		c.MonitorHealth(ctx, time.Hour, time.Second)
		close(done)
	}()
	cancel()
	<-done
	if c.Healthy() {
		t.Fatal("Healthy() = true without a connection")
	}
}
