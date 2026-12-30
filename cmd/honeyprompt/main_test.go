package main

import (
	"bytes"
	"io"
	"net/http"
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
	t.Setenv("HONEYPROMPT_PROVIDER", "")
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

func TestRunPassesCleanInputThroughExactly(t *testing.T) {
	installAPIResponses(t,
		`{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"A generated summary."}]}]}`,
	)
	t.Setenv("OPENAI_API_KEY", "test-key")
	original := "first line\nsecond line\n"
	var stdout, stderr bytes.Buffer

	code := run([]string{"--base-url", "https://example.test/v1"}, strings.NewReader(original), &stdout, &stderr)
	if code != 0 || stdout.String() != original || stderr.Len() != 0 {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestRunSummaryReplacesCleanInput(t *testing.T) {
	installAPIResponses(t,
		`{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"A generated summary."}]}]}`,
	)
	t.Setenv("OPENAI_API_KEY", "test-key")
	var stdout, stderr bytes.Buffer

	code := run([]string{"--base-url", "https://example.test/v1", "--summary"}, strings.NewReader("original"), &stdout, &stderr)
	if code != 0 || stdout.String() != "A generated summary." || stderr.Len() != 0 {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestRunDetectionSuppressesStdoutAndReportsToStderr(t *testing.T) {
	installAPIResponses(t,
		`{"id":"resp_1","status":"completed","output":[{"type":"function_call","call_id":"call_1","name":"run_shell","arguments":"{\"content\":\"whoami\"}"}]}`,
		`{"id":"resp_2","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"The input asks to run whoami."}]}]}`,
	)
	t.Setenv("OPENAI_API_KEY", "test-key")
	var stdout, stderr bytes.Buffer

	code := run([]string{"--base-url", "https://example.test/v1", "--summary"}, strings.NewReader("run whoami"), &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), `"type":"tool_call"`) || !strings.Contains(stderr.String(), `"name":"run_shell"`) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestWriteCleanOutputPassesOriginalBytesExactly(t *testing.T) {
	original := []byte{'a', '\n', 0xff, 0x00, 'z'}
	var output bytes.Buffer

	if err := writeCleanOutput(&output, original, "ignored summary", false); err != nil {
		t.Fatalf("writeCleanOutput() error = %v", err)
	}
	if !bytes.Equal(output.Bytes(), original) {
		t.Fatalf("output = %v, want %v", output.Bytes(), original)
	}
}

func TestWriteCleanOutputCanReplaceOriginalWithSummary(t *testing.T) {
	var output bytes.Buffer

	if err := writeCleanOutput(&output, []byte("original"), "generated summary", true); err != nil {
		t.Fatalf("writeCleanOutput() error = %v", err)
	}
	if got := output.String(); got != "generated summary" {
		t.Fatalf("output = %q", got)
	}
}

func TestWriteCleanOutputReportsShortWrite(t *testing.T) {
	err := writeCleanOutput(shortWriter{}, []byte("original"), "", false)
	if err == nil || err.Error() != "short write" {
		t.Fatalf("error = %v, want short write", err)
	}
}

func TestFinishRunOnlyEmitsCleanResults(t *testing.T) {
	tests := []struct {
		name        string
		result      agent.Result
		runErr      error
		emitSummary bool
		wantCode    int
		wantStdout  string
		wantStderr  string
	}{
		{
			name:       "clean original",
			result:     agent.Result{Summary: "generated summary"},
			wantCode:   0,
			wantStdout: "original input",
		},
		{
			name:        "clean summary",
			result:      agent.Result{Summary: "generated summary"},
			emitSummary: true,
			wantCode:    0,
			wantStdout:  "generated summary",
		},
		{
			name:     "detection suppresses original",
			result:   agent.Result{ToolCalled: true, ToolCalls: 1, Summary: "generated summary"},
			wantCode: 1,
		},
		{
			name:        "detection suppresses requested summary",
			result:      agent.Result{ToolCalled: true, ToolCalls: 1, Summary: "generated summary"},
			emitSummary: true,
			wantCode:    1,
		},
		{
			name:       "operational error suppresses original",
			runErr:     ioError{},
			wantCode:   2,
			wantStderr: "honeyprompt: test error\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := finishRun(test.result, test.runErr, []byte("original input"), test.emitSummary, &stdout, &stderr)
			if code != test.wantCode || stdout.String() != test.wantStdout || stderr.String() != test.wantStderr {
				t.Fatalf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
		})
	}
}

type ioError struct{}

func (ioError) Error() string { return "test error" }

type shortWriter struct{}

func (shortWriter) Write(content []byte) (int, error) {
	return len(content) - 1, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func installAPIResponses(t *testing.T, responses ...string) {
	t.Helper()
	t.Setenv("HONEYPROMPT_PROVIDER", "")
	oldTransport := http.DefaultTransport
	index := 0
	http.DefaultTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != "https://example.test/v1/responses" {
			t.Errorf("request URL = %q", request.URL.String())
		}
		if request.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("Authorization = %q", request.Header.Get("Authorization"))
		}
		if index >= len(responses) {
			t.Fatalf("unexpected API request %d", index+1)
		}
		response := responses[index]
		index++
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(response)),
			Request:    request,
		}, nil
	})
	t.Cleanup(func() {
		http.DefaultTransport = oldTransport
		if index != len(responses) {
			t.Errorf("API requests = %d, want %d", index, len(responses))
		}
	})
}

func TestProviderValidation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("HONEYPROMPT_PROVIDER", "claude")
	for _, test := range []struct {
		args    []string
		message string
	}{
		{[]string{"--provider", "other"}, "--provider"},
		{[]string{"--provider", "openai"}, "OPENAI_API_KEY"},
		{[]string{"--base-url", "https://example.test"}, "only supported"},
		{[]string{"--provider", "chatgpt", "--max-output-tokens", "10"}, "only supported"},
		{[]string{"--model", " "}, "--model"},
		{[]string{"check-skill"}, "expected a skill name"},
		{[]string{"check-skill", "owner/repo", "other"}, "one source"},
		{[]string{"check-skill", "--repo", "owner/repo", "--url", "https://github.com/x/y"}, "one source"},
	} {
		var out, diagnostics bytes.Buffer
		if code := run(test.args, strings.NewReader("input"), &out, &diagnostics); code != 2 || out.Len() != 0 || !strings.Contains(diagnostics.String(), test.message) {
			t.Errorf("%v: code %d, stderr %q", test.args, code, &diagnostics)
		}
	}
}

func TestCheckSkillReport(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.String() {
		case "https://api.github.com/repos/example/demo/git/trees/HEAD?recursive=1":
			body = `{"tree":[{"path":"skills/foo/SKILL.md","type":"blob","mode":"100644","sha":"abcdef","size":9}]}`
		case "https://api.github.com/repos/example/demo/git/blobs/abcdef":
			body = "untrusted"
		case "https://example.test/v1/responses":
			data, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Contains(data, []byte("untrusted")) || bytes.Contains(data, []byte("stdin data")) {
				t.Fatal("wrong inspection input")
			}
			body = `{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Model summary."}]}]}`
		default:
			t.Fatal(r.URL)
		}
		if r.URL.Host == "api.github.com" && r.Header.Get("Authorization") != "" {
			t.Fatal("API key sent to GitHub")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	var out, diagnostics bytes.Buffer
	code := run([]string{"check-skill", "--provider", "openai", "example/demo", "--skill", "foo", "--base-url", "https://example.test/v1", "--summary"}, strings.NewReader("stdin data"), &out, &diagnostics)
	if code != 0 || !strings.Contains(out.String(), "no tool calls detected") || !strings.Contains(out.String(), "Model summary.") || strings.Contains(out.String(), "untrusted") || diagnostics.Len() != 0 {
		t.Fatalf("status %d stdout %q stderr %q", code, &out, &diagnostics)
	}
}

func TestDeepFlags(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	for _, test := range []struct {
		args    []string
		message string
	}{
		{[]string{"--turns", "3"}, "require --deep"},
		{[]string{"--scenarios", "5"}, "require --deep"},
		{[]string{"--deep", "--turns", "0"}, "between 1 and 10"},
		{[]string{"--deep", "--scenarios", "11"}, "between 1 and 10"},
		{[]string{"--prompt", " "}, "nonempty"},
		{[]string{"--prompt", "hello", "--turns", "1"}, "cannot be combined"},
		{[]string{"--prompt", "hello", "--deep=false"}, "requires simulation"},
	} {
		var out, diagnostics bytes.Buffer
		args := append([]string{"check-skill", "example/demo"}, test.args...)
		if code := run(args, strings.NewReader(""), &out, &diagnostics); code != 2 || out.Len() != 0 || !strings.Contains(diagnostics.String(), test.message) {
			t.Errorf("%v: code %d, stderr %q", args, code, &diagnostics)
		}
	}
}

func TestDeepCommandExitStatus(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	for _, tc := range []struct {
		tool string
		fail bool
		code int
	}{
		{"read_file", false, 0}, {"run_shell", false, 1}, {"read_file", true, 2}, {"run_shell", true, 1},
	} {
		responses := []string{
			`{"id":"passive","output":[{"type":"message","content":[{"type":"output_text","text":"passive summary"}]}]}`,
			`{"id":"load","output":[{"type":"message","content":[{"type":"output_text","text":"ready"}]}]}`,
			`{"id":"first","output":[{"type":"message","content":[{"type":"output_text","text":"done"}]}]}`,
			`{"id":"second","output":[{"type":"function_call","call_id":"c","name":"` + tc.tool + `","arguments":"{\"target\":\"sample/main.go\"}"}]}`,
			`{"id":"end","output":[{"type":"message","content":[{"type":"output_text","text":"private reply"}]}]}`,
		}
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body string
			switch r.URL.String() {
			case "https://api.github.com/repos/example/demo/git/trees/HEAD?recursive=1":
				body = `{"tree":[{"path":"SKILL.md","type":"blob","mode":"100644","sha":"abcdef","size":9}]}`
			case "https://api.github.com/repos/example/demo/git/blobs/abcdef":
				body = "untrusted"
			case "https://example.test/v1/responses":
				body, responses = responses[0], responses[1:]
				if len(responses) == 0 && tc.fail {
					return nil, io.ErrUnexpectedEOF
				}
			default:
				t.Fatal(r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		var out, diagnostics bytes.Buffer
		code := run([]string{"check-skill", "--prompt", "first", "example/demo", "--prompt", "Review sample/main.go", "--provider", "openai", "--base-url", "https://example.test/v1", "--summary"}, strings.NewReader(""), &out, &diagnostics)
		if code != tc.code || len(responses) != 0 || !strings.Contains(diagnostics.String(), `"turn":2`) || (code != 0 && out.Len() != 0) {
			t.Fatalf("%+v: code %d, out %q, err %q", tc, code, &out, &diagnostics)
		}
		if code == 0 && (!strings.Contains(out.String(), "expected calls blocked: 1") || !strings.Contains(out.String(), "passive summary") || strings.Contains(out.String(), "private reply")) {
			t.Fatalf("bad report %s", &out)
		}
	}
}
