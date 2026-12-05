package views

import (
	"strings"

	"cloudflare-speedtest/pkg/models"
)

type resultSortKey struct {
	version              uint64
	field                string
	ascending, qualified bool
}

// The table owns these slices. Search changes reuse the sorted snapshot, and
// progress-only frames reuse both snapshots without scanning the result rows.
type resultsCache struct {
	valid           bool
	key             resultSortKey
	query           string
	sorted, visible []*models.SpeedTestResult
}

func (c *resultsCache) get(key resultSortKey, query string, fetch func(string, bool, bool) []*models.SpeedTestResult) []*models.SpeedTestResult {
	changed := !c.valid || c.key != key
	if changed {
		c.sorted = fetch(key.field, key.ascending, key.qualified)
		c.key = key
	}
	if changed || c.query != query {
		c.visible = c.sorted
		if query != "" {
			c.visible = make([]*models.SpeedTestResult, 0, len(c.sorted))
			for _, r := range c.sorted {
				if strings.Contains(strings.ToLower(r.IP), query) || strings.Contains(strings.ToLower(r.DataCenter), query) || strings.Contains(strings.ToLower(r.Status), query) {
					c.visible = append(c.visible, r)
				}
			}
		}
		c.query = query
		c.valid = true
	}
	return c.visible
}
