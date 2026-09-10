package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"
)

// SubStatus reports the subscription's liveness transitions.
type SubStatus struct {
	Live bool
	Err  error
}

// Subscribe keeps a persistent events.subscribe connection open until ctx is
// cancelled, reconnecting after a short pause when it drops. Events are sent
// on events; liveness changes on status. Both channels are closed on return.
func (c *Client) Subscribe(ctx context.Context, subs []Subscription, events chan<- Event, status chan<- SubStatus) {
	defer close(events)
	defer close(status)
	backoff := 750 * time.Millisecond
	for {
		err := c.subscribeOnce(ctx, subs, events, status)
		if ctx.Err() != nil {
			return
		}
		// A rejected subscription never becomes valid by retrying.
		var herr *Error
		if errors.As(err, &herr) && herr.Code == "invalid_request" {
			select {
			case status <- SubStatus{Live: false, Err: err}:
			case <-ctx.Done():
			}
			return
		}
		select {
		case status <- SubStatus{Live: false, Err: err}:
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		if backoff < 5*time.Second {
			backoff += 500 * time.Millisecond
		}
	}
}

func (c *Client) subscribeOnce(ctx context.Context, subs []Subscription, events chan<- Event, status chan<- SubStatus) error {
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "unix", c.SocketPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	line, err := json.Marshal(request{ID: "sub", Method: "events.subscribe", Params: map[string]any{"subscriptions": subs}})
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return err
	}
	rd := bufio.NewReaderSize(conn, 1<<20)
	for {
		raw, err := readLine(rd)
		if err != nil {
			return err
		}
		if len(raw) == 0 {
			continue
		}
		var probe struct {
			Event  string          `json:"event"`
			Data   json.RawMessage `json:"data"`
			Result json.RawMessage `json:"result"`
			Error  *Error          `json:"error"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			continue
		}
		switch {
		case probe.Event != "":
			select {
			case events <- Event{Kind: probe.Event, Data: probe.Data}:
			case <-ctx.Done():
				return ctx.Err()
			}
		case probe.Error != nil:
			return probe.Error
		case probe.Result != nil:
			var r struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(probe.Result, &r)
			if r.Type == "subscription_started" {
				select {
				case status <- SubStatus{Live: true}:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
	}
}
