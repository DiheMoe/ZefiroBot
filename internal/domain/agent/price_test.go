package agent

import "testing"

func TestCostPricesEachKindOfTokenAndRoundsEachToTheNearestMicroDollar(t *testing.T) {
	claude := Price{Rates: Rates{Input: 3_000_000, Output: 15_000_000, CacheRead: 300_000, CacheWrite: 3_750_000, CacheWrite1h: 6_000_000}}
	tests := []struct {
		name  string
		price Price
		usage Usage
		want  MicroUSD
	}{
		{"each kind has its own price", claude, Usage{Input: 1000, Output: 100, CacheRead: 10000, CacheWrite: 1000, CacheWrite1h: 1000}, 3000 + 1500 + 3000 + 3750 + 6000},
		{"each kind rounds on its own", claude, Usage{CacheRead: 2, CacheWrite: 1}, 1 + 4},
		{"a half rounds up", claude, Usage{CacheRead: 5}, 2},
		{"more than a million tokens", claude, Usage{Output: 2_000_001}, 30_000_015},
		{"the highest price does not overflow", Price{Rates: Rates{Output: 1_000_000_000_000}}, Usage{Output: 10_000_000}, 10_000_000_000_000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.price.Cost(tt.usage); got != tt.want {
				t.Fatalf("Cost = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestCallWhosePromptExceedsATierThresholdIsPricedEntirelyAtTheHighestSuchTier(t *testing.T) {
	price := Price{
		Rates: Rates{Input: 1_000_000, Output: 2_000_000, CacheRead: 100_000},
		Tiers: []Tier{
			{Above: 100_000, Rates: Rates{Input: 2_000_000, Output: 3_000_000, CacheRead: 200_000}},
			{Above: 200_000, Rates: Rates{Input: 3_000_000, Output: 4_000_000, CacheRead: 300_000}},
		},
	}
	tests := []struct {
		name  string
		usage Usage
		want  MicroUSD
	}{
		{"a prompt at the threshold uses the base rates", Usage{Input: 100_000, Output: 1000}, 100_000 + 2000},
		{"cache reads count toward the prompt", Usage{Input: 1, CacheRead: 100_000, Output: 1000}, 2 + 20_000 + 3000},
		{"above the lower threshold", Usage{Input: 100_001, Output: 1000}, 200_002 + 3000},
		{"above both thresholds", Usage{Input: 200_001, Output: 1000}, 600_003 + 4000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := price.Cost(tt.usage); got != tt.want {
				t.Fatalf("Cost = %d, want %d", got, tt.want)
			}
		})
	}
}
