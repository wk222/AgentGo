package agent

import "testing"

func TestLeaseGivesOverlappingChildrenOfOneNameTheirOwnSession(t *testing.T) {
	a, releaseA := leaseSubagentSession("sess_t1:sub:工程师")
	b, releaseB := leaseSubagentSession("sess_t1:sub:工程师")
	c, releaseC := leaseSubagentSession("sess_t1:sub:工程师")
	defer releaseC()
	defer releaseB()
	if a != "sess_t1:sub:工程师" || b != "sess_t1:sub:工程师~2" || c != "sess_t1:sub:工程师~3" {
		t.Fatalf("leases = %q %q %q", a, b, c)
	}
	releaseA()
	again, releaseAgain := leaseSubagentSession("sess_t1:sub:工程师")
	defer releaseAgain()
	if again != a {
		t.Fatalf("a finished child's session should be reused by the next one, got %q", again)
	}
}

// A member that works twice in a row keeps one conversation: only overlap forks a new session.
func TestLeaseReusesTheSessionOfFollowingHandOffs(t *testing.T) {
	for i := 0; i < 3; i++ {
		sid, release := leaseSubagentSession("sess_t2:sub:架构师")
		if sid != "sess_t2:sub:架构师" {
			t.Fatalf("hand-off %d got %q", i, sid)
		}
		release()
	}
}

func TestLeaseKeepsDifferentBasesApart(t *testing.T) {
	a, releaseA := leaseSubagentSession("sess_t3:sub")
	b, releaseB := leaseSubagentSession("sess_t3:sub:审查员")
	defer releaseA()
	defer releaseB()
	if a == b || b != "sess_t3:sub:审查员" {
		t.Fatalf("leases = %q %q", a, b)
	}
}
