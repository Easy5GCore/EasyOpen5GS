package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
)

const stageBase = "/run/easyopen5gs/stage"

// validator builds the command for a staged entry file.
type validator func(stageEntry string, args []string) ([]string, error)

// validators are the native checks run on a staged entry. "yaml" and
// "chrony" are handled in validate itself.
var validators = map[string]validator{
	"nft": func(entry string, _ []string) ([]string, error) {
		return []string{"nft", "-c", "-f", entry}, nil
	},
	"systemd-analyze": func(entry string, _ []string) ([]string, error) {
		return []string{"systemd-analyze", "verify", entry}, nil
	},
	// BIND: named.conf with every zone it loads (-z).
	"named-checkconf": func(entry string, _ []string) ([]string, error) {
		return []string{"named-checkconf", "-z", entry}, nil
	},
	// Prometheus's configuration, with the file_sd lists it names.
	"promtool": func(entry string, _ []string) ([]string, error) {
		return []string{"promtool", "check", "config", entry}, nil
	},
}

func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request) {
	var req agentapi.ValidateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	resp, err := s.validate(r.Context(), req)
	if err != nil {
		st, code := statusFor(err)
		writeErr(w, st, code, err)
		return
	}
	writeJSON(w, resp)
}

func (s *Server) validate(ctx context.Context, req agentapi.ValidateRequest) (*agentapi.ValidateResponse, error) {
	root, err := checkDir(req.Root)
	if err != nil {
		return nil, err
	}
	if req.Entry == "" || strings.Contains(req.Entry, "..") || filepath.IsAbs(req.Entry) {
		return nil, fmt.Errorf("entry must be a relative path inside root: %w", errInvalid)
	}
	for rel := range req.Overlay {
		if strings.Contains(rel, "..") || filepath.IsAbs(rel) {
			return nil, fmt.Errorf("overlay path %q must be relative: %w", rel, errInvalid)
		}
	}
	for _, rel := range req.Remove {
		if rel == "" || strings.Contains(rel, "..") || filepath.IsAbs(rel) {
			return nil, fmt.Errorf("removed path %q must be relative: %w", rel, errInvalid)
		}
	}
	if req.Validator == "chrony" {
		return validateChronyRequest(ctx, root, req)
	}

	if req.Validator == "yaml" {
		content, ok := req.Overlay[req.Entry]
		if !ok {
			b, err := os.ReadFile(filepath.Join(root, req.Entry))
			if err != nil {
				return nil, err
			}
			content = string(b)
		}
		start := time.Now()
		var v any
		resp := &agentapi.ValidateResponse{Command: "yaml parse " + req.Entry, OK: true, Duration: time.Since(start)}
		if err := yaml.Unmarshal([]byte(content), &v); err != nil {
			resp.OK = false
			resp.ExitCode = 1
			resp.Output = err.Error()
			resp.Issues = []agentapi.Issue{{File: req.Entry, Severity: "error", Message: err.Error()}}
		}
		return resp, nil
	}

	build, ok := validators[req.Validator]
	if !ok {
		return nil, fmt.Errorf("unknown validator %q: %w", req.Validator, errInvalid)
	}

	if err := os.MkdirAll(stageBase, 0o700); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(stageBase, "v-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	// Copy the live component directory (if it exists yet), then apply the
	// draft overlay.
	if _, statErr := os.Stat(root); errors.Is(statErr, os.ErrNotExist) {
		err = nil
	} else {
		err = copyTree(root, stage)
	}
	if err != nil {
		return nil, fmt.Errorf("stage copy: %w", err)
	}
	for _, rel := range req.Remove {
		if err := os.Remove(filepath.Join(stage, rel)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	for rel, content := range req.Overlay {
		c, err := substituteSecrets(content, req.Secrets)
		if err != nil {
			return nil, err
		}
		dst := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, rewriteRoot([]byte(c), root, stage), 0o600); err != nil {
			return nil, err
		}
	}

	entry := filepath.Join(stage, req.Entry)
	argv, err := build(entry, req.Args)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, argv[0], argv[1:]...)
	cmd.Dir = stage
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	start := time.Now()
	runErr := cmd.Run()
	out := buf.String()
	if len(out) > 64*1024 {
		out = out[:64*1024] + "\n… (truncated)"
	}
	out = strings.ReplaceAll(out, stage, root)
	out = RedactLogLine(out)
	resp := &agentapi.ValidateResponse{
		OK:       runErr == nil,
		Command:  strings.ReplaceAll(strings.Join(argv, " "), stage, root),
		Output:   out,
		Duration: time.Since(start),
	}
	if ee, ok := runErr.(*exec.ExitError); ok {
		resp.ExitCode = ee.ExitCode()
	} else if runErr != nil {
		resp.ExitCode = -1
		resp.Output += "\n" + runErr.Error()
	}
	if !resp.OK {
		resp.Issues = parseIssues(req.Validator, out, root)
	}
	return resp, nil
}

// rewriteRoot points absolute references to the live root at the stage, so
// includes resolve against the draft rather than the live files.
func rewriteRoot(b []byte, root, stage string) []byte {
	return bytes.ReplaceAll(b, []byte(root+"/"), []byte(stage+"/"))
}

func parseIssues(_, out, _ string) []agentapi.Issue {
	var issues []agentapi.Issue
	if len(issues) == 0 {
		// Fall back to every ERROR line without a location.
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "ERROR") || strings.Contains(strings.ToLower(l), "error") {
				issues = append(issues, agentapi.Issue{Severity: "error", Message: strings.TrimSpace(l)})
			}
			if len(issues) >= 20 {
				break
			}
		}
	}
	return issues
}

func copyTree(root, stage string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		dst := filepath.Join(stage, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, rewriteRoot(b, root, stage), 0o600)
	})
}
