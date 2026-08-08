package service

import "testing"

func batchItem(recipient string, amount int64) BatchItem {
	return BatchItem{Input: CreateDisbursementInput{
		RecipientName: recipient,
		AccountNumber: "1234567890",
		BankCode:      "BCA",
		Amount:        amount,
	}}
}

func TestHashBatchRequest(t *testing.T) {
	base := []BatchItem{
		batchItem("Budi Santoso", 1_250_000),
		batchItem("Siti Rahayu", 5_000_000),
	}

	baseHash, err := hashBatchRequest(base)
	if err != nil {
		t.Fatalf("hashBatchRequest: %v", err)
	}

	t.Run("the same batch hashes identically", func(t *testing.T) {
		same := []BatchItem{
			batchItem("Budi Santoso", 1_250_000),
			batchItem("Siti Rahayu", 5_000_000),
		}

		got, err := hashBatchRequest(same)
		if err != nil {
			t.Fatalf("hashBatchRequest: %v", err)
		}
		if got != baseHash {
			t.Error("retrying the same batch must hash to the same value")
		}
	})

	t.Run("changing one item changes the hash", func(t *testing.T) {
		changed := []BatchItem{
			batchItem("Budi Santoso", 1_250_000),
			batchItem("Siti Rahayu", 50_000_000),
		}

		got, err := hashBatchRequest(changed)
		if err != nil {
			t.Fatalf("hashBatchRequest: %v", err)
		}
		if got == baseHash {
			t.Error("editing an item must not reuse the previous batch's response")
		}
	})

	t.Run("reordering items changes the hash", func(t *testing.T) {
		reordered := []BatchItem{
			batchItem("Siti Rahayu", 5_000_000),
			batchItem("Budi Santoso", 1_250_000),
		}

		got, err := hashBatchRequest(reordered)
		if err != nil {
			t.Fatalf("hashBatchRequest: %v", err)
		}
		if got == baseHash {
			t.Error("results are reported by index, so order is part of the request identity")
		}
	})

	t.Run("dropping an item changes the hash", func(t *testing.T) {
		shorter := []BatchItem{batchItem("Budi Santoso", 1_250_000)}

		got, err := hashBatchRequest(shorter)
		if err != nil {
			t.Fatalf("hashBatchRequest: %v", err)
		}
		if got == baseHash {
			t.Error("a shorter batch is a different request")
		}
	})

	t.Run("an item that will be rejected still contributes to the hash", func(t *testing.T) {
		invalidAmount := []BatchItem{
			batchItem("Budi Santoso", 1_250_000),
			batchItem("Siti Rahayu", 9_000),
		}

		got, err := hashBatchRequest(invalidAmount)
		if err != nil {
			t.Fatalf("hashBatchRequest: %v", err)
		}
		if got == baseHash {
			t.Error("an invalid item is still part of what the client sent")
		}
	})
}
