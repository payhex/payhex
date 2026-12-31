package kit

import "testing"

func TestMoneyAndMetadataAndNetguard(t *testing.T) {
	m, err := ParseUSDToMicro("24.99")
	if err != nil || m != 24_990_000 {
		t.Fatalf("ParseUSDToMicro: got %d err=%v", m, err)
	}
	if got := FormatMicroUSD(24_990_000); got != "24.99" {
		t.Fatalf("FormatMicroUSD: got %s", got)
	}
	rawMicro, err := RawTokenToMicroUSD("15000000000000000000", 18)
	if err != nil || rawMicro != 15_000_000 {
		t.Fatalf("RawTokenToMicroUSD 18dec: got %d err=%v", rawMicro, err)
	}

	metaJSON, err := MarshalMetadata(map[string]string{"plan": "pro", "tenant": "t_1"})
	if err != nil {
		t.Fatalf("MarshalMetadata: %v", err)
	}
	parsed := ParseMetadata(metaJSON)
	if parsed["plan"] != "pro" || parsed["tenant"] != "t_1" {
		t.Fatalf("ParseMetadata mismatch: %+v", parsed)
	}

	if SanitizeCSVCell("=SUM(A1)") != "'=SUM(A1)" {
		t.Fatalf("CSV formula not sanitized")
	}
	if SanitizeCSVCell("  +cmd") != "'  +cmd" {
		t.Fatalf("leading space formula not sanitized")
	}
	if !IPAllowed("1.2.3.4", `["1.2.3.0/24"]`) {
		t.Fatalf("expected CIDR match")
	}
	if IPAllowed("1.2.3.4", `not-json`) {
		t.Fatalf("corrupt allowlist must fail closed")
	}

	key, err := ParseMasterKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := EncryptEnvelope(key, "aad:1", "whsec_secret123")
	if err != nil {
		t.Fatal(err)
	}
	pt, err := DecryptEnvelope(key, "aad:1", enc)
	if err != nil || pt != "whsec_secret123" {
		t.Fatalf("decrypt mismatch: %q err=%v", pt, err)
	}
	if _, err := DecryptEnvelope(key, "aad:wrong", enc); err == nil {
		t.Fatalf("wrong AAD must fail decryption")
	}
}

func TestRPCSourceIdentity(t *testing.T) {
	cfg := Config{RPCBSC: "https://a.provider.co.uk/key1,https://b.PROVIDER.co.uk.:443/key2,http://127.0.0.1,http://[::ffff:127.0.0.1]:8080/rpc,https://backup.co.uk,ftp://invalid.local"}
	urls := cfg.RPCURLsForChain("bsc")
	if len(urls) != 3 || urls[0] != "https://a.provider.co.uk/key1" || urls[1] != "http://127.0.0.1" || urls[2] != "https://backup.co.uk" {
		t.Fatalf("unexpected sources: %v", urls)
	}
}

func TestUSDInputGrammar(t *testing.T) {
	for _, v := range []string{"+10", "1e2", "-0.01", "0.0000001", "2.", "9223372036854.775808"} {
		if _, err := ParseUSDToMicro(v); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
	for _, d := range []uint8{6, 18} {
		m, err := RawTokenToMicroUSD(RawTokenAmount(1234567, d), d)
		if m != 1234567 || err != nil {
			t.Fatal(d, m, err)
		}
	}
}
