package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
)

// DirectedTimeout caps an invocation including its requested fetches.
const DirectedTimeout = 10 * time.Minute

var _ directed.Runner = Local{}

// RunDirected runs one whole invocation and delegates requests to fetch.
func (l Local) RunDirected(ctx context.Context, scraper string, start directed.Start, fetch directed.Fetch) (directed.Result, error) {
	argv, python, err := l.command(scraper)
	if err != nil {
		return directed.Result{}, err
	}
	if fetch == nil || start.MaxRequests < 0 {
		return directed.Result{}, errors.New("directed run requires a fetcher and a nonnegative request limit")
	}
	scratch, err := os.MkdirTemp(l.Scratch, "scraper-*")
	if err != nil {
		return directed.Result{}, err
	}
	defer os.RemoveAll(scratch)
	timeout := l.timeout
	if timeout == 0 {
		timeout = DirectedTimeout
	}
	run, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if python {
		argv = append(argv, "--directed")
	}
	cmd := exec.CommandContext(run, argv[0], argv[1:]...)
	cmd.Dir = scratch
	cmd.Env = []string{}
	if python {
		cmd.Env = []string{"PYTHONDONTWRITEBYTECODE=1"}
	}
	cmd.WaitDelay = time.Second
	stderr := &capped{limit: MaxStderr, stop: cancel}
	cmd.Stderr = stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return directed.Result{}, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return directed.Result{}, err
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return directed.Result{}, err
	}
	stop := context.AfterFunc(run, func() {
		in.Close()
		out.Close()
	})
	defer stop()

	start.Version = directed.Version
	result, protocolErr := exchange(run, in, bufio.NewReader(out), start, fetch)
	in.Close()
	runErr := run.Err()
	if protocolErr != nil && protocolErr != io.EOF {
		cancel()
	}
	waitErr := cmd.Wait()
	switch {
	case stderr.over:
		err = fmt.Errorf("wrote more than %d bytes to stderr", MaxStderr)
	case ctx.Err() != nil:
		err = ctx.Err()
	case runErr != nil || errors.Is(run.Err(), context.DeadlineExceeded):
		err = fmt.Errorf("exceeded %s: %w", timeout, context.DeadlineExceeded)
	case protocolErr != nil && protocolErr != io.EOF:
		err = protocolErr
	case waitErr != nil:
		err = fmt.Errorf("%w: %s", waitErr, bytes.TrimSpace(stderr.buf.Bytes()))
	case protocolErr != nil:
		err = errors.New("exited without a directed result")
	}
	if err != nil {
		return directed.Result{}, fmt.Errorf("scraper %s: %w", scraper, err)
	}
	return result, nil
}

func exchange(ctx context.Context, in io.WriteCloser, out *bufio.Reader, start directed.Start, fetch directed.Fetch) (directed.Result, error) {
	var result directed.Result
	if err := directed.WriteFrame(in, directed.Frame{Start: &start}, directed.MaxInputFrame); err != nil {
		return result, err
	}
	for id := 1; ; id++ {
		frame, err := directed.ReadFrame(out, directed.MaxOutputFrame)
		if err != nil {
			return result, err
		}
		if frame.Result != nil {
			result, err = directed.DecodeResult(frame.Result)
			if err != nil {
				return result, err
			}
			in.Close()
			if _, err := out.ReadByte(); err != io.EOF {
				return result, errors.New("unexpected output after the directed result")
			}
			return result, nil
		}
		req := frame.Request
		if req == nil || req.ID != id || req.URL == "" {
			return result, fmt.Errorf("expected directed request %d or a final result", id)
		}
		if id > start.MaxRequests {
			return result, fmt.Errorf("directed request budget exceeded (%d)", start.MaxRequests)
		}
		if !((req.Method == "GET" && len(req.Form) == 0) || (req.Method == "POST" && !req.Capture)) {
			return result, fmt.Errorf("directed request %d: expected GET or form POST, with capture only on GET", id)
		}
		// Request frames have a smaller budget than the final result. Marshal
		// the decoded request to bound data forwarded to the fetcher.
		if data, err := json.Marshal(frame); err != nil || len(data) >= directed.MaxRequestFrame {
			return result, fmt.Errorf("directed request %d exceeds its size limit", id)
		}
		resp, err := fetch(ctx, *req)
		if err != nil {
			return result, fmt.Errorf("directed fetch %d: %w", id, err)
		}
		resp.ID = req.ID
		if len(resp.Body) > directed.MaxInputFrame*3/4 {
			return result, fmt.Errorf("directed response %d exceeds its size limit", id)
		}
		if err := directed.WriteFrame(in, directed.Frame{Response: &resp}, directed.MaxInputFrame); err != nil {
			return result, err
		}
	}
}
