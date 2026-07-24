package dna

import "testing"

func TestEstimateTokens(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{name: "empty input is zero", in: "", want: 0},
		{name: "whitespace only is zero", in: "   \n\t ", want: 0},
		// 15 chars => ceil(15/4)=4, but 8 words => word floor wins.
		{name: "symbol dense text uses word floor", in: "a b c d e f g h", want: 8},
		// 10 chars => ceil(10/4)=3, 1 word => char rule wins.
		{name: "long single word uses char rule", in: "abcdefghij", want: 3},
		{name: "single char", in: "a", want: 1},
		{name: "card line", in: "F:app/order/OrderService.java|service", want: 10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EstimateTokens(tt.in); got != tt.want {
				t.Fatalf("EstimateTokens(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

func TestEstimateTokensIsDeterministic(t *testing.T) {
	const in = "C:OrderService\n m:save(Order):Order\n x:OrderRepository repo"
	first := EstimateTokens(in)
	for i := 0; i < 5; i++ {
		if got := EstimateTokens(in); got != first {
			t.Fatalf("call %d returned %d, want stable %d", i, got, first)
		}
	}
}

func TestEstimateTokensGrowsWithInput(t *testing.T) {
	small := "C:OrderService"
	large := small + "\n" + small

	if EstimateTokens(large) <= EstimateTokens(small) {
		t.Fatalf("expected larger input to estimate more tokens: small=%d large=%d",
			EstimateTokens(small), EstimateTokens(large))
	}
}
