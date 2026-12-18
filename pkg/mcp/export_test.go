package mcp

import (
	"context"
	"net/url"
)

// What the external tests need of the live code.

type (
	EventStream = eventStream
	EventFrame  = eventFrame
)

func OpenEvents(ctx context.Context, c *Client, query url.Values) (*EventStream, error) {
	return c.openEvents(ctx, query)
}
