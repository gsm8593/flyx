package handler

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestFlyxMigrationSources(t *testing.T) {
	if githubRepo != "gsm8593/flyx" {
		t.Fatal(githubRepo)
	}
	for _, owner := range []string{"kure29", "seren233", "gsm8593"} {
		for _, path := range []string{"github.com/" + owner + "/flyx/releases/download/1.2.3/install.sh", "api.github.com/repos/" + owner + "/flyx/releases/latest"} {
			up, err := parseGHMirrorPath(path, "")
			if err != nil || !strings.Contains(up.url, "/gsm8593/flyx/") {
				t.Fatal(path, err)
			}
		}
	}
}
func TestPanelUpgradeHelperRecovery(t *testing.T) {
	for _, stage := range []string{"success", "inspect", "pull", "health", "rollback"} {
		t.Run(stage, func(t *testing.T) {
			d := t.TempDir()
			for _, n := range []string{".env", "docker-compose.yml"} {
				for suffix, data := range map[string]string{"": "new", ".upgrade.bak": "old"} {
					if err := os.WriteFile(d+"/"+n+suffix, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := os.WriteFile(d+"/docker", []byte(`#!/bin/sh
case "$*" in
 "compose ps -q "*) echo "$4";;
 inspect*) [ "$STAGE" != inspect ] || exit 1; printf 'sha256:%064d\n' 1;;
 "compose pull "*) [ "$STAGE" != pull ];;
 "compose up "*) touch attempted; [ "$STAGE" = success ];;
 *"--pull never"*) grep -q 'sha256:' .rollback.* || exit 2; touch recovered; [ "$STAGE" != rollback ];;
 *) exit 3;; esac`), 0700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", (&systemUpgradeExecutor{}).helperScript())
			cmd.Env = []string{"PATH=" + d + ":/bin:/usr/bin", "PANEL_DEPLOY_DIR=" + d, "STAGE=" + stage}
			out, err := cmd.CombinedOutput()
			if (err == nil) != (stage == "success") {
				t.Fatal(string(out))
			}
			want := "old"
			if stage == "success" {
				want = "new"
			}
			for _, n := range []string{".env", "docker-compose.yml"} {
				b, _ := os.ReadFile(d + "/" + n)
				if string(b) != want {
					t.Fatal(n)
				}
			}
			_, err = os.Stat(d + "/recovered")
			if (err == nil) != (stage == "health" || stage == "rollback") {
				t.Fatal(string(out))
			}
			if stage == "rollback" && !strings.Contains(string(out), "回滚失败") {
				t.Fatal(string(out))
			}
			if stage == "health" && !strings.Contains(string(out), "已恢复原镜像") {
				t.Fatal(string(out))
			}
		})
	}
}
