package client

import "net/url"

// SetBaseURLForTest points a client at another base address AFTER its
// transport was chosen from the environment: the test of the address guard
// needs the strict transport of the default address aimed at a non-public
// literal, which no environment value can do (an override lifts the guard).
func (c *Client) SetBaseURLForTest(u *url.URL) { c.base = u }
