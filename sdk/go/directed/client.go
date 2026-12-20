package directed

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
)

// Frame is the line-delimited JSON envelope used between the child and runner.
type Frame struct {
	Start    *Start          `json:"start,omitempty"`
	Request  *Request        `json:"request,omitempty"`
	Response *Response       `json:"response,omitempty"`
	Result   json.RawMessage `json:"result,omitempty"`
}

const (
	MaxInputFrame   = 24 << 20
	MaxOutputFrame  = 1 << 20
	MaxRequestFrame = 64 << 10
)

// WriteFrame writes one bounded, newline-terminated frame.
func WriteFrame(w io.Writer, frame Frame, max int) error {
	line, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if len(line) >= max {
		return errors.New("directed frame exceeds its size limit")
	}
	_, err = w.Write(append(line, '\n'))
	return err
}

// ReadFrame reads one bounded frame, leaving subsequent frames buffered.
func ReadFrame(r *bufio.Reader, max int) (Frame, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > max {
			return Frame{}, errors.New("directed frame exceeds its size limit")
		}
		line = append(line, part...)
		if err == nil {
			break
		}
		if err != bufio.ErrBufferFull {
			if err == io.EOF && len(line) > 0 {
				err = io.ErrUnexpectedEOF
			}
			return Frame{}, err
		}
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	if token, err := dec.Token(); token != json.Delim('{') || err != nil {
		return Frame{}, errors.New("directed frame must be an object")
	}
	key, err := dec.Token()
	if err != nil {
		return Frame{}, err
	}
	var frame Frame
	var dst any
	switch key {
	case "start":
		dst = &frame.Start
	case "request":
		dst = &frame.Request
	case "response":
		dst = &frame.Response
	case "result":
		dst = &frame.Result
	default:
		return Frame{}, errors.New("unknown directed message")
	}
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return Frame{}, err
	}
	if token, err := dec.Token(); token != json.Delim('}') || err != nil {
		return Frame{}, errors.New("directed frame needs exactly one message")
	}
	if _, err := dec.Token(); err != io.EOF {
		return Frame{}, errors.New("unexpected data after directed frame")
	}
	return frame, nil
}

// Client asks the host to fetch pages in sequence during a run.
type Client struct {
	in  *bufio.Reader
	out io.Writer
	id  int
	err error
}

func (c *Client) Get(rawURL string) (Response, error) {
	return c.request(Request{Method: "GET", URL: rawURL})
}

func (c *Client) PostForm(rawURL string, form url.Values) (Response, error) {
	return c.request(Request{Method: "POST", URL: rawURL, Form: form})
}

func (c *Client) Capture(rawURL string) (Response, error) {
	return c.request(Request{Method: "GET", URL: rawURL, Capture: true})
}

func (c *Client) request(req Request) (Response, error) {
	if c.err != nil {
		return Response{}, c.err
	}
	c.id++
	req.ID = c.id
	if c.err = WriteFrame(c.out, Frame{Request: &req}, MaxRequestFrame); c.err != nil {
		return Response{}, c.err
	}
	frame, err := ReadFrame(c.in, MaxInputFrame)
	if err == nil && (frame.Response == nil || frame.Response.ID != req.ID) {
		err = errors.New("expected the response to the current directed request")
	}
	if err != nil {
		c.err = err
		return Response{}, err
	}
	resp := *frame.Response
	if resp.Error != "" {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

// Main serves one run over stdin and stdout. Send diagnostics to stderr.
func Main(run func(*Client, Start) (Result, error)) {
	if err := Serve(os.Stdin, os.Stdout, run); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Serve runs the SDK protocol over the supplied streams.
func Serve(in io.Reader, out io.Writer, run func(*Client, Start) (Result, error)) error {
	client := &Client{in: bufio.NewReader(in), out: out}
	frame, err := ReadFrame(client.in, MaxInputFrame)
	if err != nil {
		return err
	}
	if frame.Start == nil || frame.Start.Version != Version {
		return errors.New("expected supported directed start")
	}
	result, err := run(client, *frame.Start)
	if err != nil {
		return err
	}
	if client.err != nil {
		return client.err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return WriteFrame(out, Frame{Result: data}, MaxOutputFrame)
}
