//go:build stress

// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

// MySQL LOCK TABLES does not report a SQLite busy wait, so this case stays out of the default suite.
func TestPlayerAdmissionCancelsDuringReadMySQL(t *testing.T) {
	s, src := mysqlEnv(t)
	admissionWorld(t, src, 170)
	req := AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"}
	cancelMySQLAdmissionRead(t, src, func(ctx context.Context) error {
		_, _, err := s.LoadAdmission(ctx, req)
		return err
	})
	rec, found, err := s.LoadAdmission(t.Context(), req)
	if err != nil || !found || rec.Level != 55 {
		t.Fatalf("read after the cancelled one = %+v, %t, %v", rec.Level, found, err)
	}
}

func TestResolveAdmissionCancelsMySQL(t *testing.T) {
	s, src := mysqlEnv(t)
	houseWorld(t, src)
	cancelMySQLAdmissionRead(t, src, func(ctx context.Context) error {
		_, _, err := s.ResolveAdmission(ctx, 10, "Dono")
		return err
	})
	if _, found, err := s.ResolveAdmission(t.Context(), 10, "Dono"); err != nil || !found {
		t.Fatalf("read after the cancelled one: %t, %v", found, err)
	}
}

func TestReadAdmissionPolicyCancelsMySQL(t *testing.T) {
	s, src := mysqlEnv(t)
	houseWorld(t, src)
	q := AdmissionPolicyQuery{
		Character:     AdmissionRequest{AccountID: 10, GUID: 100, Name: "Dono"},
		AuthAccountID: 10,
	}
	cancelMySQLAdmissionRead(t, src, func(ctx context.Context) error {
		_, err := s.ReadAdmissionPolicy(ctx, q)
		return err
	})
	if policy, err := s.ReadAdmissionPolicy(t.Context(), q); err != nil || policy != (AdmissionPolicy{}) {
		t.Fatalf("admission policy after cancellation = %+v, %v", policy, err)
	}
}

func cancelMySQLAdmissionRead(t *testing.T, src db.Source, read func(context.Context) error) {
	t.Helper()
	release := holdPlayersLock(t, src)
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- read(ctx) }()

	const blockedRead = "SELECT COUNT(*) AS n FROM information_schema.PROCESSLIST " +
		"WHERE DB = DATABASE() AND ID <> CONNECTION_ID() AND STATE = 'Waiting for table metadata lock' " +
		"AND INFO LIKE 'SELECT % FROM `players` WHERE %'"
	deadline := time.Now().Add(5 * time.Second)
	for dbtest.Count(t, src, blockedRead) == 0 {
		select {
		case err := <-done:
			t.Fatalf("read ended before reaching the players lock: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("read did not reach the players lock")
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled read ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("read ignored cancellation")
	}
}
