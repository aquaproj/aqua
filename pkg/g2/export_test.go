package g2

import "time"

// SetNow replaces the clock the client compares Pending.Until with.
func SetNow(c *Client, now func() time.Time) {
	c.now = now
}
