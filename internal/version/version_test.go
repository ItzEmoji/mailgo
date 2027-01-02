package version

import "testing"

func TestStringContainsAllBuildInformation(t *testing.T) {
	oldVersion, oldCommit, oldDate := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = oldVersion, oldCommit, oldDate })

	Version, Commit, Date = "1.2.3", "abc1234", "2027-01-01T00:00:00Z"
	want := "mailgo 1.2.3 (commit abc1234, built 2027-01-01T00:00:00Z)"
	if got := String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
