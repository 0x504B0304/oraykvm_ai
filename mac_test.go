package main

import (
	"a2web/internal/mcu"
	"context"
	"testing"
	"time"
)

func TestMacConsumeOnce(t *testing.T) {
	s := &server{source: "venc", origin: "http://127.0.0.1:8311", lease: "test", until: time.Now().Add(time.Minute)}
	const body = `{"lease":"test","nonce":"one"}`
	if simulatePOST(s, "mac/apply", body).Code == 200 {
		t.Fatal("default preview exposed HID")
	}
	calls := 0
	s.mac = &macTrial{next: "apply", nonce: "one", action: "wake", at: time.Now(), send: func(ctx context.Context, a, domain string) (int, error) { calls++; return 2, nil }}
	if simulatePOST(s, "mac/apply", body).Code != 200 || simulatePOST(s, "mac/apply", body).Code != 409 || calls != 1 {
		t.Fatal("action was not single use")
	}
	if _, err := parseMac(`{"scene":"content_only","action":"finish","note":"x"}`, []string{"navigate"}); err == nil {
		t.Fatal("partial evidence is not success")
	}
	if _, err := parseMac(`{"scene":"content_only","action":"partial","note":"x"}`, []string{"navigate"}); err != nil {
		t.Fatal(err)
	}
}

func TestMacGuards(t *testing.T) {
	for _, raw := range []string{`{"action":"launch","scene":"chrome_result","note":"x"}`, `{"action":"navigate","scene":"exact_url","note":"x"}`, `{"action":"finish","scene":"example","note":"x"}`, `{"scene":"wallpaper","action":"wake","text":"bad","note":"x"}`} {
		if _, err := parseMac(raw, nil); err == nil {
			t.Fatal(raw)
		}
	}
	if _, err := parseMac(`{"scene":"blocked","action":"navigate","note":"x"}`, []string{"url"}); err == nil {
		t.Fatal("wrong scene")
	}
	if _, err := parseMac(`{"scene":"exact_url","action":"navigate","note":"x"}`, []string{"url"}); err != nil {
		t.Fatal(err)
	}
	var enc mcu.Encoder
	if _, err := enc.MacGesture("arbitrary"); err == nil {
		t.Fatal("arbitrary input")
	}
	pairs, err := enc.MacGesture("url")
	if err != nil || len(pairs) != 19 {
		t.Fatal("url")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	_, err = sendPairs(ctx, pairs, func(seq uint16, p []byte) bool {
		calls++
		cancel()
		if seq == 1 && (p[7] != 3 || p[8] != 0 || p[9] != 0) {
			t.Fatal("no release")
		}
		return seq == 1
	})
	if err == nil || calls != 2 {
		t.Fatal("missing ack must release and stop")
	}
}
