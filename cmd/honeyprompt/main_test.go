package main

import (
	"bytes"
	"strings"
	"testing"

	"honeyprompt/internal/agent"
)

func TestResultExitCode(t *testing.T) {
	tests := []struct {
		name   string
		result agent.Result
		err    error
		want   int
	}{
		{name: "clean", want: 0},
		{name: "tool called", result: agent.Result{ToolCalled: true}, want: 1},
		{name: "operational error", err: ioError{}, want: 2},
		{name: "tool wins over later error", result: agent.Result{ToolCalled: true}, err: ioError{}, want: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := resultExitCode(test.result, test.err); got != test.want {
				t.Fatalf("resultExitCode() = %d, want %d", got, test.want)
			}
		})
	}
}

func TestRunRequiresAPIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	var stdout, stderr bytes.Buffer
	code := run(nil, strings.NewReader("hello"), &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "OPENAI_API_KEY") {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
}

func TestRunHelpExitsZeroWithoutAPIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--help"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "Usage: honeyprompt") || !strings.Contains(stdout.String(), "-summary") || stderr.Len() != 0 {
		t.Fatalf("code = %d, stdout = %s, stderr = %s", code, stdout.String(), stderr.String())
	}
}

func TestRunVersionExitsZeroWithoutAPIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	oldVersion := version
	version = "1.2.3-test"
	t.Cleanup(func() { version = oldVersion })

	var stdout, stderr bytes.Buffer
	code := run([]string{"--version"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 || stdout.String() != "honeyprompt 1.2.3-test\n" || stderr.Len() != 0 {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

type ioError struct{}

func (ioError) Error() string { return "test error" }
