package upstream

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Opt-in upstream transport pool (decision 95, issue #105).
//
// Transports are strictly isolated by (origin, TLS identity digest, network
// policy revision, response header timeout) and rotated after maxTransportAge
// so idle connections never outlive policy changes or certificates indefinitely.
// Calls marked Target.NoReplay (approval-spent / task calls) never use the pool.
const (
	maxPooledTransports = 128
	maxTransportAge     = 2 * time.Minute
	poolIdleTimeout     = 30 * time.Second
)

type transportKey struct {
	origin    string
	tlsDigest string
	policyRev uint64
	timeout   time.Duration
}

type pooledTransport struct {
	tr        *http.Transport
	createdAt time.Time
	lastUsed  time.Time
}

func originKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

func (c *Client) pooledTransport(t Target, d *dialer) (*http.Transport, bool) {
	origin := originKey(t.URL)
	if origin == "" {
		return nil, false
	}
	key := transportKey{
		origin:    origin,
		tlsDigest: t.TLS.Fingerprint(),
		policyRev: c.policyRevision(),
		timeout:   t.Timeout,
	}
	now := time.Now()
	c.poolMu.Lock()
	if c.pool == nil {
		c.pool = make(map[transportKey]*pooledTransport)
	}
	var retired []*http.Transport
	if entry, ok := c.pool[key]; ok {
		if now.Sub(entry.createdAt) < maxTransportAge {
			entry.lastUsed = now
			tr := entry.tr
			c.poolMu.Unlock()
			return tr, true
		}
		retired = append(retired, entry.tr)
		delete(c.pool, key)
	}
	// Evict expired entries (and oldest if still at capacity).
	if len(c.pool) >= maxPooledTransports {
		var oldestKey transportKey
		var oldestTime time.Time
		hasOldest := false
		for k, e := range c.pool {
			if now.Sub(e.createdAt) >= maxTransportAge || now.Sub(e.lastUsed) >= poolIdleTimeout {
				retired = append(retired, e.tr)
				delete(c.pool, k)
				continue
			}
			if !hasOldest || e.lastUsed.Before(oldestTime) {
				oldestKey, oldestTime, hasOldest = k, e.lastUsed, true
			}
		}
		if len(c.pool) >= maxPooledTransports && hasOldest {
			retired = append(retired, c.pool[oldestKey].tr)
			delete(c.pool, oldestKey)
		}
	}
	tr := &http.Transport{
		Proxy:                 nil, // never HTTP(S)_PROXY: the dialer must see the real destination
		DialContext:           d.dial,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: t.Timeout,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       poolIdleTimeout,
		TLSClientConfig:       tlsConfig(t.TLS),
	}
	c.pool[key] = &pooledTransport{tr: tr, createdAt: now, lastUsed: now}
	c.poolMu.Unlock()
	for _, old := range retired {
		old.CloseIdleConnections()
	}
	return tr, true
}

// CloseIdleConnections closes all idle pooled upstream connections (if any).
func (c *Client) CloseIdleConnections() {
	c.poolMu.Lock()
	old := c.pool
	c.pool = nil
	c.poolMu.Unlock()
	for _, e := range old {
		e.tr.CloseIdleConnections()
	}
}
