package workspace

import "testing"

func TestParseLineStatsWithRenamesAndBinaryFiles(t *testing.T) {
	stats := parseLineStats("4\t1\tsource\tname.go\x00" +
		"1\t2\t\x00old.go\x00new.go\x00" +
		"-\t-\tasset.png\x00" +
		"20\t30\tpartial")
	for path, want := range map[string]GitLineStats{
		"source\tname.go": {Added: 4, Deleted: 1},
		"new.go":          {Added: 1, Deleted: 2},
		"asset.png":       {Binary: true},
	} {
		if got := stats[path]; got == nil || *got != want {
			t.Errorf("stats for %q = %+v, want %+v", path, got, want)
		}
	}
	if len(stats) != 3 {
		t.Fatalf("parsed unexpected files: %v", stats)
	}
}
