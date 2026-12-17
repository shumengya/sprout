package hook

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/agent/platform"
)

func TestHookShellAndTimeout(t *testing.T) {
	sh := platform.Shells{Bash: &platform.Shell{Path: "custom-bash"}, PowerShell: &platform.Shell{Path: "custom-pwsh"}}
	h := Handler{Command: "echo unix", CommandWindows: "echo windows"}
	opts, err := h.options("data", false, sh)
	if err != nil || opts.Timeout != 600*time.Second || opts.Path != "custom-bash" || opts.Args[len(opts.Args)-1] != h.Command {
		t.Fatal(opts, err)
	}
	sh.Windows = true
	h.Timeout = 10
	opts, err = h.options("data", false, sh)
	if err != nil || opts.Timeout != 10*time.Second || opts.Path != "custom-pwsh" || opts.Args[len(opts.Args)-1] != h.CommandWindows {
		t.Fatal(opts, err)
	}
	opts, err = (Handler{Command: "check", Timeout: 10}).options("data", true, sh)
	if err != nil || opts.Timeout != 10*time.Millisecond || opts.Path != "check" {
		t.Fatal(opts, err)
	}
}

func TestHookShellStdinAndWorkingDirectory(t *testing.T) {
	sh := platform.DetectShells("", "")
	for _, tc := range []struct {
		shell, cmd string
		available  bool
	}{
		{"bash", `read -r ev; test -f marker && test -n "$SPROUT_HOOK_DIR" && test -n "$CLAUDE_PROJECT_DIR" && printf 'stdin:%s' "$ev"`, sh.Bash != nil},
		{"powershell", `if (!(Test-Path marker) -or !$env:SPROUT_HOOK_DIR -or !$env:CLAUDE_PROJECT_DIR) {exit 6}; 'stdin:' + [Console]::In.ReadToEnd()`, sh.PowerShell != nil},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			if !tc.available {
				t.Skip("未安装对应 shell")
			}
			dir, cwd := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(cwd, "marker"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			set, err := Compile(dir, map[string][]Rule{UserPromptSubmit: {{Hooks: []Handler{{Type: "command", Command: tc.cmd, Shell: tc.shell, Timeout: 10}}}}}, sh)
			if err != nil {
				t.Fatal(err)
			}
			in := Input{Meta: Meta{Cwd: cwd}, Event: UserPromptSubmit, Prompt: "probe"}
			if err := set.Run(t.Context(), &in, slog.Default()); err != nil || !strings.Contains(in.AdditionalContext, `"hook_event_name":"UserPromptSubmit"`) {
				t.Fatal(err, in)
			}
		})
	}
}
