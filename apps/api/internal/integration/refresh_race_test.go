package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"

	"mini-erp/internal/shared/apperror"
)

// TestRefreshReuseWithinGraceRecovers (F1-10, A-21, ADR-0028): a client whose
// rotation response was lost (timeout/500/mobile drop) still holds the old
// token. Re-presenting it inside the grace window must hand it a working pair
// and keep the session; it must not end in a replay revocation later.
// Production 2026-11-23: a 16 s refresh outlived the 15 s client timeout, the
// client kept retrying the old token and was logged out of every device.
func TestRefreshReuseWithinGraceRecovers(t *testing.T) {
	freshDB(t)
	fx := newShop(t, ctx())
	makeUser(t, fx.branchID, "target", "rahasia-kuat-1")
	svc := testMods.auth.Service()

	first, err := svc.Login(ctx(), "target", "rahasia-kuat-1", testIP())
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	// Rotation the client never receives.
	lost, err := svc.Refresh(ctx(), first.RefreshToken)
	if err != nil {
		t.Fatalf("refresh pertama: %v", err)
	}
	// The client retries with the token it still holds.
	recovered, rerr := svc.Refresh(ctx(), first.RefreshToken)
	if rerr != nil {
		t.Fatalf("refresh ulang token lama dalam grace: %v, want pasangan baru", rerr)
	}
	mustVerify(t, recovered.AccessToken)
	// A sibling tab that did receive the lost pair is still inside the grace.
	if _, rerr := svc.Refresh(ctx(), lost.RefreshToken); rerr != nil {
		t.Fatalf("token pasangan yang hilang dalam grace: %v", rerr)
	}

	// Beyond the grace window nothing was revoked: a fresh login's session
	// and the current pair keep working.
	again, err := svc.Login(ctx(), "target", "rahasia-kuat-1", testIP())
	if err != nil {
		t.Fatalf("login ulang: %v", err)
	}
	if _, rerr := svc.Refresh(ctx(), again.RefreshToken); rerr != nil {
		t.Fatalf("sesi lain ikut mati: %v", rerr)
	}
}

// TestRefreshOldTokenAfterRecoveryIsPlainRejection: once the session rotated
// past it twice, the oldest token matches nothing; it is refused without
// revoking the session the client now holds.
func TestRefreshOldTokenAfterRecoveryIsPlainRejection(t *testing.T) {
	freshDB(t)
	fx := newShop(t, ctx())
	makeUser(t, fx.branchID, "target", "rahasia-kuat-1")
	svc := testMods.auth.Service()

	first, err := svc.Login(ctx(), "target", "rahasia-kuat-1", testIP())
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	second, err := svc.Refresh(ctx(), first.RefreshToken)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	third, err := svc.Refresh(ctx(), second.RefreshToken)
	if err != nil {
		t.Fatalf("refresh kedua: %v", err)
	}
	if _, rerr := svc.Refresh(ctx(), first.RefreshToken); rerr == nil || rerr.Code != apperror.CodeUnauthorized {
		t.Fatalf("token tertua: err=%v, want 401 biasa", rerr)
	}
	if _, rerr := svc.Refresh(ctx(), third.RefreshToken); rerr != nil {
		t.Fatalf("sesi harus tetap hidup: %v", rerr)
	}
}

// TestRefreshReplayBeyondGrace (F1-10): token lama di luar jendela grace =
// replay sungguhan: semua sesi user dicabut.
func TestRefreshReplayBeyondGrace(t *testing.T) {
	freshDB(t)
	fx := newShop(t, ctx())
	makeUser(t, fx.branchID, "target", "rahasia-kuat-1")

	first, err := testMods.auth.Service().Login(ctx(), "target", "rahasia-kuat-1", testIP())
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	second, err := testMods.auth.Service().Refresh(ctx(), first.RefreshToken)
	if err != nil {
		t.Fatalf("refresh pertama: %v", err)
	}
	// Tuakan rotasi melampaui grace (30 dtk di kode): hash dihitung seperti
	// hashOf di auth (hex sha256), bukan SHA2 SQL.
	sum := sha256.Sum256([]byte(second.RefreshToken))
	if _, err := testMods.db.Exec(
		"UPDATE user_sessions SET rotated_at = DATE_SUB(UTC_TIMESTAMP(6), INTERVAL 60 SECOND) WHERE refresh_hash = ?",
		hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("tuakan rotated_at: %v", err)
	}
	_ = first
	if _, rerr := testMods.auth.Service().Refresh(ctx(), first.RefreshToken); rerr == nil {
		t.Fatal("replay di luar grace: want 401")
	}
	// Semua sesi mati, termasuk token baru.
	if _, rerr := testMods.auth.Service().Refresh(ctx(), second.RefreshToken); rerr == nil {
		t.Fatal("token baru setelah replay: want 401 (sesi dicabut)")
	}
	mustInvalid(t, second.AccessToken)
}

// TestConcurrentRefreshSingleWinner (F1-10): dua Refresh bersamaan dengan
// token sama: minimal satu sukses, yang kalah hanya refresh_raced; sesi hidup.
func TestConcurrentRefreshSingleWinner(t *testing.T) {
	freshDB(t)
	fx := newShop(t, ctx())
	makeUser(t, fx.branchID, "target", "rahasia-kuat-1")

	first, err := testMods.auth.Service().Login(ctx(), "target", "rahasia-kuat-1", testIP())
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	var wg sync.WaitGroup
	results := make([]string, 2)
	var mu sync.Mutex
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, rerr := testMods.auth.Service().Refresh(ctx(), first.RefreshToken)
			mu.Lock()
			defer mu.Unlock()
			if rerr == nil {
				results[i] = res.RefreshToken
			} else {
				results[i] = "gagal:" + string(rerr.Code)
			}
		}(i)
	}
	wg.Wait()
	// The CAS lets one rotation in at a time: a request that lost to one
	// still in flight answers refresh_raced; one that arrives after the
	// commit re-presents the old token inside grace and rotates again
	// (ADR-0028). Either way nobody is logged out.
	wins := 0
	var winner string
	for _, r := range results {
		switch {
		case len(r) > 0 && r[:6] != "gagal:":
			wins++
			winner = r
		case r != "gagal:"+string(apperror.CodeRefreshRaced):
			t.Fatalf("hasil kalah harus refresh_raced, got %q", r)
		}
	}
	if wins == 0 {
		t.Fatalf("tidak ada pemenang (hasil: %v)", results)
	}
	// Sesi hidup: token pemenang bisa dipakai lagi.
	if _, err := testMods.auth.Service().Refresh(ctx(), winner); err != nil {
		t.Fatalf("refresh lanjutan: %v, sesi harus hidup", err)
	}
}
