package services

import "testing"

func TestWithinRoot(t *testing.T) {
	root := "/srv/backups"
	cases := map[string]bool{
		"/srv/backups/job/run.tar.gz": true,
		"/srv/backups/run.enc":        true,
		"/srv/backups":                false, // the root itself is never a file to delete
		"/srv/backups/../etc/passwd":  false,
		"/srv/backups2/run":           false, // prefix match must not count
		"/etc/passwd":                 false,
		"/srv":                        false,
	}
	for p, want := range cases {
		if got := withinRoot(root, p); got != want {
			t.Errorf("withinRoot(%q, %q) = %v, want %v", root, p, got, want)
		}
	}
}
