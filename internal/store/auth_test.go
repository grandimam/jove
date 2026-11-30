package store

import (
	"context"
	"testing"
	"time"
)

func TestSessions(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	clock := useFakeClock(s)
	u, _, err := s.GitHubSignIn(ctx, GitHubIdentity{ID: 9, Login: "Mia"}, SealedTokens{Access: []byte("sealed")})
	if err != nil || u.Handle != "mia" {
		t.Fatalf("sign-in = %+v, %v", u, err)
	}
	token, err := s.CreateSession(ctx, u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.SessionUser(ctx, token); err != nil || got != u {
		t.Fatalf("session = %+v, %v", got, err)
	}
	_, err = s.SessionUser(ctx, "js_forged")
	wantKind(t, err, ErrUnauthorized)
	clock.advance(2 * time.Hour)
	_, err = s.SessionUser(ctx, token)
	wantKind(t, err, ErrUnauthorized)

	fresh, _ := s.CreateSession(ctx, u.ID, time.Hour)
	if err := s.DeleteSession(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	_, err = s.SessionUser(ctx, fresh)
	wantKind(t, err, ErrUnauthorized)
}

func TestDeviceLoginStates(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	clock := useFakeClock(s)
	u := user(t, s, "mia")

	d, err := s.StartDeviceLogin(ctx, "jove CLI on laptop", 10*time.Minute)
	if err != nil || len(d.UserCode) != 9 {
		t.Fatalf("start = %+v, %v", d, err)
	}
	_, _, err = s.RedeemDeviceLogin(ctx, d.DeviceCode)
	wantKind(t, err, ErrPending)
	if client, err := s.DeviceLoginClient(ctx, d.UserCode); err != nil || client != "jove CLI on laptop" {
		t.Fatalf("client = %q, %v", client, err)
	}
	if err := s.DecideDeviceLogin(ctx, u, d.UserCode, true); err != nil {
		t.Fatal(err)
	}
	token, who, err := s.RedeemDeviceLogin(ctx, d.DeviceCode)
	if err != nil || who != u {
		t.Fatalf("redeem = %v %+v", err, who)
	}
	_, _, err = s.RedeemDeviceLogin(ctx, d.DeviceCode)
	wantKind(t, err, ErrNotFound) // once only

	if got, err := s.APITokenUser(ctx, token); err != nil || got != u {
		t.Fatalf("token user = %+v, %v", got, err)
	}
	if err := s.RevokeAPIToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	_, err = s.APITokenUser(ctx, token)
	wantKind(t, err, ErrUnauthorized)

	// Expired codes can't be approved or redeemed.
	late, _ := s.StartDeviceLogin(ctx, "slow", time.Minute)
	clock.advance(2 * time.Minute)
	wantKind(t, s.DecideDeviceLogin(ctx, u, late.UserCode, true), ErrNotFound)
	_, _, err = s.RedeemDeviceLogin(ctx, late.DeviceCode)
	wantKind(t, err, ErrNotFound)
}
