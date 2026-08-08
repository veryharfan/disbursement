package model

import "testing"

func TestCalculateAdminFee(t *testing.T) {
	tests := []struct {
		name   string
		amount int64
		want   int64
	}{
		{"minimum allowed amount", 10_000, StandardAdminFee},
		{"well below the threshold", 1_250_000, StandardAdminFee},
		{"one rupiah below the threshold", 4_999_999, StandardAdminFee},
		{"exactly at the threshold", 5_000_000, HighAmountAdminFee},
		{"one rupiah above the threshold", 5_000_001, HighAmountAdminFee},
		{"far above the threshold", 900_000_000, HighAmountAdminFee},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := CalculateAdminFee(test.amount); got != test.want {
				t.Errorf("CalculateAdminFee(%d) = %d, want %d", test.amount, got, test.want)
			}
		})
	}
}

func TestCalculateAdminFeeThresholdIsInclusive(t *testing.T) {
	below := CalculateAdminFee(HighAmount - 1)
	atThreshold := CalculateAdminFee(HighAmount)

	if below == atThreshold {
		t.Fatalf("fee did not change at the threshold: %d at %d and %d at %d",
			below, HighAmount-1, atThreshold, HighAmount)
	}
	if atThreshold != HighAmountAdminFee {
		t.Errorf("amount == HighAmount should use the high fee, got %d", atThreshold)
	}
}

func TestDisbursementStatusIsFinal(t *testing.T) {
	tests := map[DisbursementStatus]bool{
		StatusPending:  false,
		StatusApproved: true,
		StatusRejected: true,
	}

	for status, want := range tests {
		if got := status.IsFinal(); got != want {
			t.Errorf("%s.IsFinal() = %v, want %v", status, got, want)
		}
	}
}

func TestDisbursementStatusIsValidTarget(t *testing.T) {
	tests := map[DisbursementStatus]bool{
		StatusApproved: true,
		StatusRejected: true,
		StatusPending:  false,
		"":             false,
		"CANCELLED":    false,
		"approved":     false,
	}

	for status, want := range tests {
		if got := status.IsValidTarget(); got != want {
			t.Errorf("%q.IsValidTarget() = %v, want %v", status, got, want)
		}
	}
}
