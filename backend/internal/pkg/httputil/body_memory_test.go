package httputil

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/tidwall/gjson"
)

type bodyReaderOnly struct{ io.Reader }

type bodyDataEOFReader struct{ *bytes.Reader }

func (r bodyDataEOFReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if r.Len() == 0 {
		return n, io.EOF
	}
	return n, err
}

func TestReadRequestBodyChunksPreservesContent(t *testing.T) {
	for _, size := range []int{0, 1, 512, 513, 1 << 20, (2 << 20) + 17} {
		body := bytes.Repeat([]byte{'x'}, size)
		for _, declared := range []int64{-1, 0, 1, int64(size), 1 << 40} {
			t.Run(fmt.Sprintf("size_%d_length_%d", size, declared), func(t *testing.T) {
				req := &http.Request{Body: io.NopCloser(bodyReaderOnly{bytes.NewReader(body)}), ContentLength: declared, Header: make(http.Header)}
				got, err := ReadRequestBodyWithPrealloc(req)
				if err != nil || !bytes.Equal(got, body) {
					t.Fatalf("body was lost or changed: %v", err)
				}
			})
		}
	}
}

func TestReadRequestBodyChunksPreservesReadErrors(t *testing.T) {
	for _, readErr := range []error{io.ErrUnexpectedEOF, errors.New("connection reset")} {
		reader := io.MultiReader(bytes.NewReader([]byte("partial")), iotest.ErrReader(readErr))
		req := &http.Request{Body: io.NopCloser(reader), ContentLength: 100, Header: make(http.Header)}
		got, err := ReadRequestBodyWithPrealloc(req)
		if !errors.Is(err, readErr) || got != nil {
			t.Fatalf("truncated body accepted: body=%q err=%v", got, err)
		}
	}
}

func TestReadRequestBodyChunksPreservesMaxBytesReader(t *testing.T) {
	body := bytes.Repeat([]byte{'x'}, (2<<20)+1)
	req := &http.Request{Body: http.MaxBytesReader(nil, io.NopCloser(bytes.NewReader(body)), 2<<20), ContentLength: int64(len(body)), Header: make(http.Header)}
	got, err := ReadRequestBodyWithPrealloc(req)
	var limitErr *http.MaxBytesError
	if !errors.As(err, &limitErr) || limitErr.Limit != 2<<20 || got != nil {
		t.Fatalf("body limit changed: len=%d err=%v", len(got), err)
	}
}

func TestLargeRequestBodyReadCompatibility(t *testing.T) {
	const declared = 8 << 20
	const chunkBoundary = (3 << 20) - 512
	for _, tc := range []struct {
		name      string
		size      int
		declared  int64
		wireLimit int64
		dataEOF   bool
	}{
		{name: "known_exact_at_wire_limit", size: declared, declared: declared, wireLimit: declared},
		{name: "known_short_plain_EOF", size: 7<<20 + 17, declared: declared, wireLimit: declared},
		{name: "known_extra_byte_with_EOF", size: declared + 1, declared: declared, wireLimit: declared + 1, dataEOF: true},
		{name: "known_above_wire_limit", size: declared, declared: declared, wireLimit: declared - 1},
		{name: "misleading_large_length", size: 2<<20 + 7, declared: 256 << 20, wireLimit: declared},
		{name: "unknown_aligned_EOF", size: chunkBoundary, declared: -1, wireLimit: chunkBoundary},
		{name: "unknown_probe_byte_at_EOF", size: chunkBoundary + 1, declared: -1, wireLimit: chunkBoundary + 1, dataEOF: true},
		{name: "unknown_probe_byte_before_more_data", size: chunkBoundary + 7, declared: -1, wireLimit: chunkBoundary + 7},
		{name: "unknown_above_wire_limit_at_probe", size: chunkBoundary + 1, declared: -1, wireLimit: chunkBoundary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.Repeat([]byte{'x'}, tc.size)
			copy(body[len(body)-5:], "end!\n")
			var source io.Reader = bytes.NewReader(body)
			if tc.dataEOF {
				source = bodyDataEOFReader{bytes.NewReader(body)}
			}
			budget := NewBodyMemoryBudget(40 << 20)
			ctx, release := WithRequestBodyMemoryBudget(t.Context(), budget)
			defer release()
			var received int64
			monitored := requestBodyBudgetReaderFunc(func(p []byte) (int, error) {
				used := requestBodyBudgetUsed(budget)
				if used < int64(len(p)) {
					t.Fatal("read buffer is not charged to the request budget")
				}
				if tc.declared == 256<<20 && used > received+requestBodyReadMaxInitCap {
					t.Fatal("unread declared bytes caused an eager large allocation")
				}
				n, err := source.Read(p)
				received += int64(n)
				return n, err
			})
			req := &http.Request{
				Body:          http.MaxBytesReader(nil, io.NopCloser(monitored), tc.wireLimit),
				ContentLength: tc.declared,
			}
			got, err := ReadRequestBodyWithPrealloc(req.WithContext(ctx))
			if int64(tc.size) > tc.wireLimit {
				var maxErr *http.MaxBytesError
				var readErr *RequestBodyReadError
				if got != nil || !errors.As(err, &maxErr) || maxErr.Limit != tc.wireLimit ||
					!errors.As(err, &readErr) || readErr.BytesRead != tc.wireLimit {
					t.Fatalf("wire limit or read progress changed: len=%d err=%v", len(got), err)
				}
			} else if err != nil || !bytes.Equal(got, body) {
				t.Fatalf("read changed bytes: len=%d err=%v", len(got), err)
			}
			if used := requestBodyBudgetUsed(budget); used != int64(cap(got)) {
				t.Fatalf("budget retained %d bytes, want %d", used, cap(got))
			}
		})
	}
}

func TestLargeRequestBodyRetainsOnlyTheBudgetedBuffer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		size     int64
		declared int64
		budget   int64
	}{
		{name: "known", size: 8 << 20, declared: 8 << 20, budget: 14 << 20},
		{name: "unknown_eof", size: (3 << 20) - 512, declared: -1, budget: 2*((3<<20)-512) + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := NewBodyMemoryBudget(tc.budget)
			ctx, release := WithRequestBodyMemoryBudget(t.Context(), budget)
			defer release()
			payload := bytes.Repeat([]byte{'x'}, int(tc.size))
			req := newRequestWithBody(t, payload, "").WithContext(ctx)
			req.ContentLength = tc.declared
			got, err := ReadRequestBodyWithPrealloc(req)
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("request did not fit without the avoidable copy/probe allocation: %v", err)
			}
			if got := requestBodyBudgetUsed(budget); got != tc.size {
				t.Fatalf("only final buffer may stay charged: used=%d want=%d", got, tc.size)
			}
			release()
			if used := requestBodyBudgetUsed(budget); used != 0 {
				t.Fatalf("handler cleanup retained %d bytes", used)
			}
		})
	}
}

func TestKnownLargeBodyFallsBackUnderTransientBudgetPressure(t *testing.T) {
	const bodySize = 8 << 20
	budget := NewBodyMemoryBudget(2*bodySize + 1)
	ctx, release := WithRequestBodyMemoryBudget(t.Context(), budget)
	defer release()
	otherCtx, releaseOther := WithRequestBodyMemoryBudget(t.Context(), budget)
	defer releaseOther()
	if err := reserveRequestBodyMemory(otherCtx, 3<<20); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte{'x'}, bodySize)
	reader := bytes.NewReader(payload)
	req := newRequestWithBody(t, payload, "").WithContext(ctx)
	req.Body = io.NopCloser(requestBodyBudgetReaderFunc(func(p []byte) (int, error) {
		// Not enough room for early consolidation. Free the other request's
		// storage only after the current request has read further.
		if reader.Len() <= 1<<20 {
			releaseOther()
		}
		return reader.Read(p)
	}))
	got, err := ReadRequestBodyWithPrealloc(req)
	if err != nil || !bytes.Equal(got, payload) || requestBodyBudgetUsed(budget) != bodySize {
		t.Fatalf("bounded fallback did not preserve payload and accounting: len=%d err=%v", len(got), err)
	}
}

func TestKnownLargeBodyReadErrorAndCancellationAfterProgress(t *testing.T) {
	const size = (7 << 20) + 13
	for _, transportError := range []error{nil, io.ErrUnexpectedEOF} {
		name := "canceled"
		if transportError != nil {
			name = "transport_error_takes_precedence"
		}
		t.Run(name, func(t *testing.T) {
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			budget := NewBodyMemoryBudget(32 << 20)
			ctx, release := WithRequestBodyMemoryBudget(parent, budget)
			defer release()
			if err := reserveRequestBodyMemory(ctx, 100); err != nil {
				t.Fatal(err)
			}
			reader := bytes.NewReader(bytes.Repeat([]byte{'x'}, size))
			req := &http.Request{ContentLength: 8 << 20, Body: io.NopCloser(requestBodyBudgetReaderFunc(func(p []byte) (int, error) {
				n, err := reader.Read(p)
				if reader.Len() == 0 {
					cancel()
					return n, transportError
				}
				return n, err
			}))}
			want := transportError
			if want == nil {
				want = context.Canceled
			}
			got, err := ReadRequestBodyWithPrealloc(req.WithContext(ctx))
			var readErr *RequestBodyReadError
			if got != nil || !errors.Is(err, want) || !errors.As(err, &readErr) || readErr.BytesRead != size {
				t.Fatalf("canceled/premature read misclassified: len=%d err=%v", len(got), err)
			}
			if used := requestBodyBudgetUsed(budget); used != 100 {
				t.Fatalf("failed request retained temporaries or refunded unrelated bytes: %d", used)
			}
		})
	}
}

func TestLargeHTTPBodyStillAllowsStreamedResponse(t *testing.T) {
	body := bytes.Repeat([]byte{'x'}, 8<<20)
	copy(body, `{"model":"gpt-5","stream":true,"input":"`)
	copy(body[len(body)-2:], `"}`)
	unblock := make(chan struct{})
	server := httptest.NewServer(WithBodyReadTimeout(http.MaxBytesHandler(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		got, err := ReadLenientJSONRequestBodyWithPrealloc(req, int64(len(body)))
		if err != nil || !bytes.Equal(got, body) || !gjson.ValidBytes(got) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Body-Transfer", strings.Join(req.TransferEncoding, ","))
		_, _ = io.WriteString(w, "data: first\n\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		select {
		case <-unblock:
			_, _ = io.WriteString(w, "data: second\n\n")
		case <-req.Context().Done():
		}
	}), int64(len(body))), 5*time.Second))
	defer server.Close()
	for _, unknown := range []bool{false, true} {
		name, transfer := "content-length", ""
		if unknown {
			name, transfer = "http1-chunked", "chunked"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if unknown {
				req.ContentLength = -1
			}
			resp, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" ||
				resp.Header.Get("X-Body-Transfer") != transfer {
				t.Fatalf("HTTP body or response framing changed: status=%d", resp.StatusCode)
			}
			scanner := bufio.NewScanner(resp.Body)
			if !scanner.Scan() || scanner.Text() != "data: first" {
				t.Fatalf("first event was not flushed before the stream ended: %v", scanner.Err())
			}
			select {
			case unblock <- struct{}{}:
			case <-ctx.Done():
				t.Fatalf("stream ended before the test released the second event: %v", ctx.Err())
			}
			if !scanner.Scan() || scanner.Text() != "" || !scanner.Scan() || scanner.Text() != "data: second" {
				t.Fatalf("remaining stream did not finish: %v", scanner.Err())
			}
		})
	}
}

func BenchmarkReadLargeBody(b *testing.B) {
	for _, size := range []int{512 << 10, 69 << 20} {
		b.Run(fmt.Sprintf("bytes_%d", size), func(b *testing.B) {
			body := bytes.Repeat([]byte{'x'}, size)
			b.ReportAllocs()
			b.SetBytes(int64(size))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				req := &http.Request{Body: io.NopCloser(bodyReaderOnly{bytes.NewReader(body)}), ContentLength: int64(size), Header: make(http.Header)}
				got, err := ReadRequestBodyWithPrealloc(req)
				if err != nil || !bytes.Equal(got, body) {
					b.Fatalf("body changed: %v", err)
				}
			}
		})
	}
}

func BenchmarkLargeRequestBodyIngress(b *testing.B) {
	for _, tc := range []struct {
		name       string
		size       int
		unknown    bool
		compressed bool
		oversize   bool
		pretty     bool
	}{
		{name: "known_512KiB", size: 512 << 10},
		{name: "known_8MiB", size: 8 << 20},
		{name: "known_32MiB", size: 32 << 20},
		{name: "known_32MiB_with_whitespace", size: 32 << 20, pretty: true},
		{name: "known_69MiB", size: 69 << 20},
		// The existing chunk ladder reaches this size exactly at a chunk boundary.
		{name: "unknown_chunk_boundary", size: (32 << 20) - 512, unknown: true},
		{name: "unknown_partial_tail", size: (32 << 20) + (384 << 10), unknown: true},
		{name: "gzip_decoded_chunk_boundary", size: (32 << 20) - 512, compressed: true},
		{name: "gzip_decoded_oversize", size: maxDecompressedBodySize + 1, compressed: true, oversize: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			prefix, suffix := []byte(`{"model":"gpt-5","stream":true,"input":"`), []byte(`"}`)
			if tc.pretty {
				prefix = []byte("{\n\t\"model\": \"gpt-5\",\n\t\"stream\": true,\n\t\"input\": \"")
			}
			body := bytes.Repeat([]byte{'x'}, tc.size)
			copy(body, prefix)
			copy(body[len(body)-len(suffix):], suffix)
			wire, encoding := body, ""
			if tc.compressed {
				var compressed bytes.Buffer
				enc := gzip.NewWriter(&compressed)
				if _, err := enc.Write(body); err != nil {
					b.Fatal(err)
				}
				if err := enc.Close(); err != nil {
					b.Fatal(err)
				}
				wire, encoding = compressed.Bytes(), "gzip"
			}
			declared := int64(len(wire))
			if tc.unknown {
				declared = -1
			}
			budget := NewBodyMemoryBudget(1 << 30)
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				req := &http.Request{
					Body:          http.MaxBytesReader(nil, io.NopCloser(bodyReaderOnly{bytes.NewReader(wire)}), 96<<20),
					ContentLength: declared,
					Header:        make(http.Header),
				}
				if encoding != "" {
					req.Header.Set("Content-Encoding", encoding)
				}
				ctx, release := WithRequestBodyMemoryBudget(req.Context(), budget)
				got, err := ReadLenientJSONRequestBodyWithPrealloc(req.WithContext(ctx), 96<<20)
				release()
				if tc.oversize {
					var maxErr *http.MaxBytesError
					if got != nil || !errors.As(err, &maxErr) || maxErr.Limit != maxDecompressedBodySize {
						b.Fatalf("decompression limit changed: %v", err)
					}
					continue
				}
				if err != nil || !bytes.Equal(got, body) {
					b.Fatalf("body changed: %v", err)
				}
			}
		})
	}
}
