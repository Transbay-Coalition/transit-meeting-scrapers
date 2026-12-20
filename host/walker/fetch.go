package walker

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// maxFollowUpBytes bounds the responses held for reuse across a pass.
const maxFollowUpBytes = 16 << 20

type followResponse struct {
	ready    chan struct{}
	raw      []byte
	final    *url.URL
	err      error
	canceled bool
}

func (c *Adapter) fetch(ctx context.Context, u string) ([]byte, *url.URL, error) {
	return c.fetchFrom(ctx, u, c.base)
}

func (c *Adapter) fetchFrom(ctx context.Context, u string, approved *url.URL) ([]byte, *url.URL, error) {
	requested, err := pageAddress(u, approved)
	if err != nil {
		return nil, nil, err
	}
	if f, ok := c.fetcher.(PageFetcher); ok {
		raw, effective, err := f.FetchPage(ctx, requested.String())
		if err != nil {
			return nil, nil, err
		}
		final, err := pageAddress(effective, approved)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: effective %w", u, err)
		}
		return raw, final, nil
	}
	raw, err := c.fetcher.Fetch(ctx, requested.String())
	if err != nil {
		return nil, nil, err
	}
	return raw, requested, nil
}

func pageAddress(raw string, approved *url.URL) (*url.URL, error) {
	page, err := url.Parse(raw)
	if err != nil || page.User != nil || page.Scheme != approved.Scheme ||
		page.Hostname() == "" || !strings.EqualFold(page.Hostname(), approved.Hostname()) || pagePort(page) != pagePort(approved) {
		return nil, fmt.Errorf("page URL %q is outside the approved origin", raw)
	}
	page.Host = approved.Host
	page.Fragment, page.RawFragment = "", ""
	return page, nil
}

func pagePort(page *url.URL) string {
	if port := page.Port(); port != "" {
		return port
	}
	if page.Scheme == "https" {
		return "443"
	}
	return "80"
}

// FollowUpUses reports logical page uses, including those satisfied by an
// earlier response. The transport counts physical requests independently.
func (c *Adapter) FollowUpUses() int {
	return int(c.followUps.Load())
}

func (c *Adapter) chargeFollowUp(ctx context.Context, u string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.followUps.Add(1) > MaxFollowUps {
		return fmt.Errorf("follow-up page limit %d reached for this pass, not fetching %s", MaxFollowUps, u)
	}
	return nil
}

// followUp charges each use to the traversal limit and shares responses by
// requested URL. The parser still runs for the meeting that needs the page.
func (c *Adapter) followUp(ctx context.Context, u string) ([]byte, *url.URL, error) {
	if err := c.chargeFollowUp(ctx, u); err != nil {
		return nil, nil, err
	}
	requested, err := pageAddress(u, c.base)
	if err != nil {
		return nil, nil, err
	}
	u = requested.String()
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		c.followMu.Lock()
		if response := c.followCache[u]; response != nil {
			c.followMu.Unlock()
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-response.ready:
			}
			if response.canceled {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			return response.raw, response.final, response.err
		}
		if c.followCache == nil {
			c.followCache = make(map[string]*followResponse)
		}
		response := &followResponse{ready: make(chan struct{})}
		c.followCache[u] = response
		c.followMu.Unlock()

		response.raw, response.final, response.err = c.fetch(ctx, u)
		c.followMu.Lock()
		if err := ctx.Err(); err != nil {
			response.raw, response.final, response.err = nil, nil, err
			response.canceled = true
		}
		if response.canceled || len(response.raw) > maxFollowUpBytes-c.followBytes {
			delete(c.followCache, u)
		} else if len(response.raw) > 0 {
			// Give retained bytes their own bounded backing array.
			body := make([]byte, len(response.raw))
			copy(body, response.raw)
			response.raw = body
			c.followBytes += len(body)
		} else {
			response.raw = nil
		}
		close(response.ready)
		c.followMu.Unlock()
		return response.raw, response.final, response.err
	}
}
