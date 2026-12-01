package db_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

func TestDuetPortalRoundTrip(t *testing.T) {
	d, _ := openTemp(t)
	if _, ok, err := d.LiveDuetPortal(); ok || err != nil {
		t.Fatalf("no portal yet: ok=%v err=%v", ok, err)
	}
	if n, err := d.InsertDuetPortal("portal", "yhq_abcd", "hash-q", t0, false); err != nil || n != 0 {
		t.Fatalf("first insert: revoked=%d err=%v", n, err)
	}
	row, ok, err := d.LiveDuetPortal()
	want := bus.DuetPortal{Name: "portal", Hash: "hash-q", Created: t0}
	if err != nil || !ok || row != want {
		t.Fatalf("row=%+v ok=%v err=%v, want %+v", row, ok, err, want)
	}
	if err := d.TouchDuetPortal("portal", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if row, _, _ = d.LiveDuetPortal(); !row.LastUsed.Equal(t0.Add(time.Hour)) {
		t.Fatalf("LastUsed = %v", row.LastUsed)
	}
}

func TestDuetPortalOnlyOneLive(t *testing.T) {
	d, _ := openTemp(t)
	must(t, errOf(d.InsertDuetPortal("portal", "yhq_aaaa", "hq1", t0, false)))
	if _, err := d.InsertDuetPortal("second", "yhq_bbbb", "hq2", t0, false); !errors.Is(err, db.ErrDuetPortalLive) {
		t.Fatalf("a second live portal token: err=%v, want ErrDuetPortalLive", err)
	}
	if row, ok, _ := d.LiveDuetPortal(); !ok || row.Hash != "hq1" {
		t.Fatalf("the refused insert changed the live token: %+v", row)
	}
	// Even with a different name, and even straight to the table, one live row only.
	rows, _ := d.ListTokens()
	if len(rows) != 1 {
		t.Fatalf("%d rows after a refused insert, want 1", len(rows))
	}
}

func TestDuetPortalReplaceRevokesInTheSameStep(t *testing.T) {
	d, _ := openTemp(t)
	must(t, errOf(d.InsertDuetPortal("portal", "yhq_aaaa", "hq1", t0, false)))
	at := t0.Add(time.Hour)
	n, err := d.InsertDuetPortal("portal", "yhq_bbbb", "hq2", at, true)
	if err != nil || n != 1 {
		t.Fatalf("replace: revoked=%d err=%v, want 1", n, err)
	}
	row, ok, _ := d.LiveDuetPortal()
	if !ok || row.Hash != "hq2" || !row.Created.Equal(at) {
		t.Fatalf("live row = %+v", row)
	}
	rows, _ := d.ListTokens()
	if len(rows) != 2 || !rows[0].Revoked.Equal(at) || !rows[1].Revoked.IsZero() {
		t.Fatalf("rows = %+v, want the old one revoked at the replace time and the new one live", rows)
	}
}

func TestDuetPortalReplaceWithNothingLive(t *testing.T) {
	d, _ := openTemp(t)
	if n, err := d.InsertDuetPortal("portal", "yhq_aaaa", "hq1", t0, true); err != nil || n != 0 {
		t.Fatalf("replace with nothing to replace: revoked=%d err=%v", n, err)
	}
}

func TestDuetPortalFailedReplaceKeepsTheOld(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.InsertNode("taken", "crew", "yhn_abcd", "hn", t0))
	must(t, errOf(d.InsertDuetPortal("portal", "yhq_aaaa", "hq1", t0, false)))
	// The new name clashes with a live node's: the whole replace rolls back.
	if _, err := d.InsertDuetPortal("taken", "yhq_bbbb", "hq2", t0.Add(time.Hour), true); !db.IsConflict(err) {
		t.Fatalf("err=%v, want a conflict", err)
	}
	if row, ok, _ := d.LiveDuetPortal(); !ok || row.Hash != "hq1" {
		t.Fatalf("the old token is not live after a failed replace: %+v ok=%v", row, ok)
	}
}

func TestDuetPortalHashIsNoOtherKind(t *testing.T) {
	d, _ := openTemp(t)
	must(t, errOf(d.InsertDuetPortal("portal", "yhq_aaaa", "hq1", t0, false)))
	if _, ok, _ := d.NodeByHash("hq1"); ok {
		t.Fatal("a portal hash found as a node")
	}
	if _, ok, _ := d.StarterByHash("hq1"); ok {
		t.Fatal("a portal hash found as a starter")
	}
	must(t, d.InsertNode("ci-1", "crew", "yhn_abcd", "hn", t0))
	if row, _, _ := d.LiveDuetPortal(); row.Hash == "hn" || row.Name == "ci-1" {
		t.Fatalf("a node is the live portal token: %+v", row)
	}
}

func TestRevokeDuetRevokesThePortalToken(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.InsertNode("ci-1", "crew", "yhn_abcd", "hn", t0))
	must(t, errOf(d.InsertDuetPortal("portal", "yhq_aaaa", "hq1", t0, false)))
	at := t0.Add(time.Minute)
	if n, err := d.RevokeDuet(at); err != nil || n != 1 {
		t.Fatalf("RevokeDuet = %d, %v, want 1", n, err)
	}
	if _, ok, _ := d.LiveDuetPortal(); ok {
		t.Fatal("the portal token is still live")
	}
	if n, ok, _ := d.NodeByHash("hn"); !ok || !n.Revoked.IsZero() {
		t.Fatal("--duet-all revoked a node")
	}
	if n, err := d.RevokeDuet(at.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("a second RevokeDuet = %d, %v, want 0", n, err)
	}
	// The name and the slot are free again.
	if _, err := d.InsertDuetPortal("portal", "yhq_bbbb", "hq2", at.Add(2*time.Hour), false); err != nil {
		t.Fatalf("a new portal token after a revoke: %v", err)
	}
}

func TestRevokeByNameRevokesThePortalToken(t *testing.T) {
	d, _ := openTemp(t)
	must(t, errOf(d.InsertDuetPortal("portal", "yhq_aaaa", "hq1", t0, false)))
	if ok, err := d.Revoke("portal", t0.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("Revoke: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := d.LiveDuetPortal(); ok {
		t.Fatal("the portal token is still live")
	}
}

func TestPortalTokenNameSharesTheLiveNameSpace(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.InsertNode("ci-1", "crew", "yhn_abcd", "hn", t0))
	if _, err := d.InsertDuetPortal("ci-1", "yhq_aaaa", "hq1", t0, false); !db.IsConflict(err) {
		t.Fatalf("a portal token named like a node: err=%v, want a conflict", err)
	}
}

func TestListTokensShowsThePortalKind(t *testing.T) {
	d, _ := openTemp(t)
	must(t, errOf(d.InsertDuetPortal("portal", "yhq_wxyz", "SECRET-HASH-FAKE-3", t0, false)))
	must(t, d.TouchDuetPortal("portal", t0.Add(time.Hour)))
	rows, err := d.ListTokens()
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	want := bus.TokenRow{Kind: bus.TokenDuetPortal, Name: "portal", Shown: "yhq_wxyz", Created: t0, LastUsed: t0.Add(time.Hour)}
	if rows[0] != want || string(rows[0].Kind) != "duet-portal" {
		t.Fatalf("row = %+v, want %+v", rows[0], want)
	}
	if got := strings.ToLower(strings.Join([]string{rows[0].Name, rows[0].Shown, rows[0].Swarm}, " ")); strings.Contains(got, "secret-hash") {
		t.Fatal("a listed row holds the hash")
	}
}

func errOf(_ int, err error) error { return err }
