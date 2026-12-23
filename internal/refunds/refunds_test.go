package refunds

import "testing"

func TestRefundSplitRemainsBalanced(t *testing.T) {
	tests := []struct {
		name                                string
		amount, balance, merchant, platform int64
	}{
		{name: "full refund from merchant", amount: 1000, balance: 1500, merchant: 1000},
		{name: "partial refund", amount: 400, balance: 1500, merchant: 400},
		{name: "merchant shortfall", amount: 1000, balance: 650, merchant: 650, platform: 350},
		{name: "platform covers all", amount: 1000, balance: 0, platform: 1000},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			merchant, platform := splitRefund(test.amount, test.balance)
			if merchant != test.merchant || platform != test.platform {
				t.Fatalf("split got merchant=%d platform=%d", merchant, platform)
			}
			if merchant+platform != test.amount {
				t.Fatalf("refund legs total %d, want %d", merchant+platform, test.amount)
			}
		})
	}
}
