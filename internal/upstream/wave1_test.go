package upstream

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type splitEOFReader struct {
	data []byte
	pos  int
}

func (r *splitEOFReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	// Deliver the final bytes with err == nil, returning EOF only on the next Read,
	// matching net/http chunked response bodies.
	return n, nil
}

func (r *splitEOFReader) Close() error { return nil }

func TestCappedBodyExactLimitSplitEOF(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 16)
	cb := &cappedBody{ReadCloser: &splitEOFReader{data: payload}, left: 16}
	buf := make([]byte, 8)
	var out []byte
	for {
		n, err := cb.Read(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("unexpected error on exact-limit body: %v", err)
		}
	}
	if !bytes.Equal(out, payload) {
		t.Fatalf("got %d bytes, want %d", len(out), len(payload))
	}

	over := &cappedBody{ReadCloser: &splitEOFReader{data: append(payload, 'b')}, left: 16}
	_, err := io.ReadAll(over)
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge for limit+1 body, got %v", err)
	}
}

func TestParseMachineTokenHugeExpiresIn(t *testing.T) {
	cases := []string{
		`{"access_token":"tok","expires_in":9223372036854775807}`,
		`{"access_token":"tok","expires_in":99999999999999999999999999}`,
		`{"access_token":"tok","expires_in":"99999999999999999999999999"}`,
	}
	for _, body := range cases {
		_, ttl, err := parseMachineToken(200, []byte(body))
		if err != nil {
			t.Fatalf("body=%s: unexpected err %v", body, err)
		}
		if ttl != machineMaxLifetime {
			t.Fatalf("body=%s: ttl=%v, want %v", body, ttl, machineMaxLifetime)
		}
	}
}
