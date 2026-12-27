package pantechapi

import (
	"context"
	"time"
)

// Poll calls check every poll interval until it reports done, returns an
// error, or ctx ends. Transient API errors (429/5xx after the client's own
// retries) are tolerated up to a few times in a row.
func (c *Client) Poll(ctx context.Context, check func(ctx context.Context) (bool, error)) error {
	transient := 0
	for {
		done, err := check(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if s := StatusOf(err); (s == 429 || s >= 500) && transient < 5 {
				transient++
			} else {
				return err
			}
		} else {
			transient = 0
			if done {
				return nil
			}
		}
		if err := c.sleep(ctx, c.poll); err != nil {
			return err
		}
	}
}

// WaitOperation waits for an operation to succeed. An empty id (a change
// that changed nothing) returns at once.
func (c *Client) WaitOperation(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	return c.Poll(ctx, func(ctx context.Context) (bool, error) {
		op, err := c.GetOperation(ctx, id)
		if err != nil {
			return false, err
		}
		switch op.Status {
		case OperationSucceeded:
			return true, nil
		case OperationFailed:
			oe := &OperationError{OperationID: op.ID, Kind: clean(op.Kind, 64)}
			if op.Failure != nil {
				oe.Code = clean(op.Failure.Code, 64)
				oe.Reason = clean(op.Failure.Reason, 500)
			}
			return false, oe
		}
		return false, nil
	})
}

// Sleep waits d, or less if ctx ends first.
func (c *Client) Sleep(ctx context.Context, d time.Duration) error { return c.sleep(ctx, d) }

// PollInterval is the waiters' poll interval.
func (c *Client) PollInterval() time.Duration { return c.poll }
