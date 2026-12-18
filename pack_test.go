package main

import (
	"os"
	"testing"
)

func TestGameVersionCandidates(t *testing.T) {
	got := gameVersionCandidates("26.4.1")
	if len(got) != 2 || got[0] != "26.4.1" || got[1] != "26.4" {
		t.Fatalf("candidates = %v", got)
	}
	got = gameVersionCandidates("1.21.11")
	if len(got) != 1 || got[0] != "1.21.11" {
		t.Fatalf("candidates = %v", got)
	}
}

// Live Modrinth probe: YOUSJ_LIVE=1 go test -run TestPackLive -v
func TestPackLive(t *testing.T) {
	if os.Getenv("YOUSJ_LIVE") != "1" {
		t.Skip("set YOUSJ_LIVE=1")
	}
	mods := [][]string{{"fabric-api"}, {"sodium"}, {"iris"}, {"ragdolls-fentbuscoding", "ragdoll-deaths"}}
	for _, mc := range []string{"1.21.11", "26.4.1", "26.3"} {
		for _, slugs := range mods {
			v, slug, err := modrinthBest(slugs, mc, "fabric", false)
			if err != nil {
				t.Logf("%s %v: ERR %v", mc, slugs, err)
				continue
			}
			_, fn, _, _ := v.primaryFile()
			t.Logf("%s %s -> %s (%s) game=%v", mc, slug, v.VersionNumber, fn, v.GameVersions)
		}
		for _, slugs := range [][]string{{"complementary-unbound", "complementary-shaders-unbound"}, {"bsl-shaders"}} {
			v, slug, err := modrinthBest(slugs, mc, "iris", true)
			if err != nil {
				t.Logf("%s %v shader: ERR %v", mc, slugs, err)
				continue
			}
			_, fn, _, _ := v.primaryFile()
			t.Logf("%s shader %s -> %s (%s) game=%v", mc, slug, v.VersionNumber, fn, v.GameVersions)
		}
	}
}
