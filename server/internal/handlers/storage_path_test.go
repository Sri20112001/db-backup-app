package handlers

import "testing"

func TestPathWithin(t *testing.T) {
	cases := []struct {
		base, p string
		want    bool
	}{
		{`D:\Backups`, `D:\Backups\orgs\o\run\a.tar`, true},
		{`D:\Backups\`, `d:\backups\a.tar`, true},
		{`D:/Backups`, `D:\Backups\a.tar`, true},
		{`D:\`, `D:\orgs\a.tar`, true},
		{`\\nas\share`, `\\nas\share\a.tar`, true},
		{`D:\Backups`, `D:\BackupsOther\a.tar`, false},
		{`D:\Backups`, `D:\Backups\..\Windows\a.dll`, false},
		{`D:\Backups`, `C:\Backups\a.tar`, false},
		{`\\nas\share`, `\\nas\other\a.tar`, false},
		{"/data", "/data/orgs/a.tar", true},
		{"/data/", "/data/a.tar", true},
		{"/", "/orgs/a.tar", true},
		{"/data", "/database/a.tar", false},
		{"/data", "/data/../etc/passwd", false},
		{"", "/data/a.tar", false},
	}
	for _, tc := range cases {
		if got := pathWithin(tc.base, tc.p); got != tc.want {
			t.Errorf("pathWithin(%q, %q) = %v, want %v", tc.base, tc.p, got, tc.want)
		}
	}
}
