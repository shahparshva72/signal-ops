package workspace

import (
	"testing"
	"time"
)

func TestSlugBase(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"Owner's Workspace", "owner-s-workspace"},
		{"  --Héllo__World!!--  ", "h-llo-world"},
		{"!!!", "workspace"},
		{string(make([]rune, 100)), "workspace"},
		{"averyveryveryveryveryveryveryveryveryverylongname", "averyveryveryveryveryveryveryveryveryver"},
	} {
		if got := slugBase(tt.in); got != tt.want {
			t.Errorf("%q: got %q want %q", tt.in, got, tt.want)
		}
	}
}

func TestSlugCandidates(t *testing.T) {
	candidates := slugCandidates("base", "user")
	if len(candidates) != 200 || candidates[0] != "base" || candidates[1] != "base-2" || candidates[9] != "base-10" {
		t.Fatalf("bad candidates: %v", candidates[:3])
	}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if seen[candidate] || len(candidate) > 60 {
			t.Fatalf("duplicate or overlong candidate %q", candidate)
		}
		seen[candidate] = true
	}
}

func TestPermissions(t *testing.T) {
	for _, tt := range []struct {
		role string
		p    permission
		want bool
	}{
		{"member", permViewWorkspace, true},
		{"member", permUpdateSettings, false},
		{"member", permManageRepositories, false},
		{"admin", permUpdateSettings, true},
		{"admin", permManageAdmins, false},
		{"admin", permTransferOwnership, false},
		{"owner", permDeleteWorkspace, true},
		{"owner", permTransferOwnership, true},
		{"missing", permViewWorkspace, false},
	} {
		if got := roleCan(tt.role, tt.p); got != tt.want {
			t.Errorf("%s/%d: got %v", tt.role, tt.p, got)
		}
	}
}

func TestMemberCursor(t *testing.T) {
	at := time.UnixMicro(123456789).UTC()
	id := "12345678-1234-1234-1234-123456789012"
	encoded := encodeMemberCursor(at, id)
	gotAt, gotID, err := decodeMemberCursor(encoded)
	if err != nil || !gotAt.Equal(at) || gotID != id {
		t.Fatalf("round trip: %v %q %v", gotAt, gotID, err)
	}
	for _, bad := range []string{"", "not-base64!", encodeMemberCursor(at, "not-a-uuid")} {
		if _, _, err := decodeMemberCursor(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestAuditCursor(t *testing.T) {
	encoded := encodeAuditCursor(42)
	if id, err := decodeAuditCursor(encoded); err != nil || id != 42 {
		t.Fatalf("round trip: %d %v", id, err)
	}
	if _, err := decodeAuditCursor(encodeAuditCursor(0)); err == nil {
		t.Fatal("zero accepted")
	}
}
