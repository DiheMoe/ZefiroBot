package exchange

import (
	"context"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestConvertedPricesRoundToTheFenOrToFourSignificantDigitsBelowOneYuan(t *testing.T) {
	price := func(s string) *Decimal {
		d, ok := ParseDecimal(s)
		if !ok {
			t.Fatalf("ParseDecimal(%q) failed", s)
		}
		return &d
	}
	r := Rate{Prices: [5]*Decimal{price("100.5"), nil, price("715.33"), price("0.0257"), price("441.5")}}
	tests := []struct {
		amount string
		want   [5]string
	}{
		{"100", [5]string{"100.50", "—", "715.33", "0.0257", "441.50"}},
		{"1", [5]string{"1.01", "—", "7.15", "0.000257", "4.42"}},
		{"12.5", [5]string{"12.56", "—", "89.42", "0.003213", "55.19"}},
		{"0.4", [5]string{"0.402", "—", "2.86", "0.0001028", "1.77"}},
		{"300000", [5]string{"301500.00", "—", "2145990.00", "77.10", "1324500.00"}},
	}
	for _, tt := range tests {
		t.Run(tt.amount, func(t *testing.T) {
			if got := converted(r, *price(tt.amount)); got != tt.want {
				t.Fatalf("converted = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGluedTextIsTheExchangeCommandOnlyWhenItNamesAKnownCurrency(t *testing.T) {
	tests := []struct {
		args string
		want bool
	}{
		{"美元", true},
		{"USD 500", true},
		{"100日元", true},
		{"走势欧元 90", true},
		{"走势usd", true},
		{"怎么样", false},
		{"美元怎么样", false},
		{"走势", true},
		{"走势怎么样", false},
		{"100", false},
		{"1美元2", false},
		{"美金 100", true},
		{"卢比 100", false},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			got, err := isQuery(context.Background(), plugin.Call{Args: tt.args})
			if err != nil || got != tt.want {
				t.Fatalf("isQuery(%q) = %v, %v, want %v", tt.args, got, err, tt.want)
			}
		})
	}
}
