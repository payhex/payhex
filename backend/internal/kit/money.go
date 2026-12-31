package kit

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/shopspring/decimal"
)

// MicroUSD represents USD scaled by 1,000,000 (1 USD = 1_000_000 micro USD).
// Strictly integer arithmetic; floats are statically forbidden across the backend.
const MicroUSDPerUSD int64 = 1_000_000

var usdInput = regexp.MustCompile(`^[0-9]{1,13}(\.[0-9]{1,6})?$`)
var microScale = decimal.NewFromInt(MicroUSDPerUSD)

// ParseUSDToMicro parses a decimal USD string (e.g. "24.99" or "100") into micro USD.
func ParseUSDToMicro(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if !usdInput.MatchString(s) {
		return 0, fmt.Errorf("expected a decimal amount with up to six fractional digits")
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return 0, fmt.Errorf("invalid usd amount %q: %w", raw, err)
	}
	scaled := d.Mul(microScale)
	if !scaled.BigInt().IsInt64() {
		return 0, fmt.Errorf("usd amount overflows int64")
	}
	return scaled.BigInt().Int64(), nil
}

// RawTokenToMicroUSD converts a raw uint256 decimal string into integer micro USD, flooring toward zero.
func RawTokenToMicroUSD(rawAmount string, decimals uint8) (int64, error) {
	s := strings.TrimSpace(rawAmount)
	if s == "" {
		return 0, fmt.Errorf("empty raw amount")
	}
	bi, ok := new(big.Int).SetString(s, 10)
	if !ok || bi.Sign() < 0 || bi.BitLen() > 256 || bi.String() != s {
		return 0, fmt.Errorf("invalid raw token integer %q", rawAmount)
	}
	num := new(big.Int).Mul(bi, big.NewInt(MicroUSDPerUSD))
	denom := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	quot := new(big.Int).Quo(num, denom)
	if !quot.IsInt64() {
		return 0, fmt.Errorf("micro usd overflow")
	}
	return quot.Int64(), nil
}

// FormatMicroUSD renders micro USD as a clean decimal string with at least 2 decimal places.
func FormatMicroUSD(micro int64) string {
	d := decimal.New(micro, -6)
	if d.Equal(d.Truncate(2)) {
		return d.StringFixed(2)
	}
	return strings.TrimRight(strings.TrimRight(d.StringFixed(6), "0"), ".")
}

// RawTokenAmount is the inverse conversion for the development payment simulator.
func RawTokenAmount(micro int64, decimals uint8) string {
	return decimal.NewFromInt(micro).Shift(int32(decimals) - 6).StringFixed(0)
}
