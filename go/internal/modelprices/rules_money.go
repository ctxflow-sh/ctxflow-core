package modelprices

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Money is exact: no floating point. A rate is USD per 1M tokens with at most rateDecimals decimals, kept as an integer
// of millionths. A count of tokens times a rate is then an integer of 10^-amountDecimals USD.

const (
	rateDecimals   = 6
	amountDecimals = 12
	// maxRateUSD is the highest price a client may set, in USD per 1M tokens.
	maxRateUSD = 1_000_000
	rateScale  = 1_000_000
)

// DecimalPattern is the shape of a price or an amount on the wire: no sign and no exponent.
var DecimalPattern = regexp.MustCompile(`^\d+(\.\d+)?$`)

// Rate is a price in USD per 1M tokens, in millionths of a dollar.
type Rate int64

// ParseRate reads a price: a decimal of at most 6 decimals, trailing zeros aside, and at most 1000000.
func ParseRate(text string) (Rate, bool) {
	if !DecimalPattern.MatchString(text) {
		return 0, false
	}
	whole, fraction, _ := strings.Cut(text, ".")
	fraction = strings.TrimRight(fraction, "0")
	whole = strings.TrimLeft(whole, "0")
	if len(fraction) > rateDecimals || len(whole) > len(strconv.Itoa(maxRateUSD)) {
		return 0, false
	}
	n, err := strconv.ParseInt("0"+whole+fraction+strings.Repeat("0", rateDecimals-len(fraction)), 10, 64)
	if err != nil || n > maxRateUSD*rateScale {
		return 0, false
	}
	return Rate(n), true
}

// String is the price as a decimal without trailing zeros.
func (r Rate) String() string { return decimalText(strconv.FormatInt(int64(r), 10), rateDecimals) }

// Amount is an exact amount of money in USD. The zero value is 0.
type Amount struct{ units big.Int }

// add adds what tokens cost at a rate.
func (a *Amount) add(tokens int64, rate Rate) {
	var product big.Int
	a.units.Add(&a.units, product.Mul(big.NewInt(tokens), big.NewInt(int64(rate))))
}

// plus adds another amount.
func (a *Amount) plus(b Amount) { a.units.Add(&a.units, &b.units) }

// Cmp compares two amounts, as big.Int.Cmp does.
func (a Amount) Cmp(b Amount) int { return a.units.Cmp(&b.units) }

// String is the amount as a decimal without trailing zeros.
func (a Amount) String() string { return decimalText(a.units.String(), amountDecimals) }

// decimalText writes the digits of a non-negative integer of 10^-scale units as a decimal.
func decimalText(digits string, scale int) string {
	if len(digits) <= scale {
		digits = strings.Repeat("0", scale+1-len(digits)) + digits
	}
	point := len(digits) - scale
	if fraction := strings.TrimRight(digits[point:], "0"); fraction != "" {
		return digits[:point] + "." + fraction
	}
	return digits[:point]
}
