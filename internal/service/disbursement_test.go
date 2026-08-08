package service

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/model"
)

func pendingDisbursement() *model.Disbursement {
	return &model.Disbursement{Status: model.StatusPending}
}

func TestValidateStatusChange(t *testing.T) {
	deletedAt := time.Now()

	tests := []struct {
		name     string
		current  *model.Disbursement
		wantCode string
	}{
		{
			name:     "pending is changeable",
			current:  pendingDisbursement(),
			wantCode: "",
		},
		{
			name:     "approved cannot be changed again",
			current:  &model.Disbursement{Status: model.StatusApproved},
			wantCode: apperr.CodeAlreadyFinalized,
		},
		{
			name:     "rejected cannot be changed again",
			current:  &model.Disbursement{Status: model.StatusRejected},
			wantCode: apperr.CodeAlreadyFinalized,
		},
		{
			name:     "soft deleted looks like it never existed",
			current:  &model.Disbursement{Status: model.StatusPending, DeletedAt: &deletedAt},
			wantCode: apperr.CodeNotFound,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			problem := validateStatusChange(test.current)

			if test.wantCode == "" {
				if problem != nil {
					t.Fatalf("expected the change to be allowed, got %s", problem.Code)
				}
				return
			}
			if problem == nil {
				t.Fatalf("expected %s, got no error", test.wantCode)
			}
			if problem.Code != test.wantCode {
				t.Errorf("got code %s, want %s", problem.Code, test.wantCode)
			}
		})
	}
}

func TestValidateStatusChangeReportsConflictNotFound(t *testing.T) {
	problem := validateStatusChange(&model.Disbursement{Status: model.StatusApproved})

	if problem.HTTPStatus != http.StatusConflict {
		t.Errorf("approving a finalized disbursement should be 409, got %d", problem.HTTPStatus)
	}
	if !containsStatus(problem.Message, "APPROVED") {
		t.Errorf("message should name the blocking status, got %q", problem.Message)
	}
}

func TestValidateDeletable(t *testing.T) {
	deletedAt := time.Now()

	if problem := validateDeletable(pendingDisbursement()); problem != nil {
		t.Fatalf("pending should be deletable, got %s", problem.Code)
	}

	problem := validateDeletable(&model.Disbursement{Status: model.StatusApproved})
	if problem == nil || problem.Code != apperr.CodeNotPending {
		t.Fatalf("approved should not be deletable, got %v", problem)
	}
	if problem.HTTPStatus != http.StatusConflict {
		t.Errorf("want 409, got %d", problem.HTTPStatus)
	}

	problem = validateDeletable(&model.Disbursement{Status: model.StatusPending, DeletedAt: &deletedAt})
	if problem == nil || problem.Code != apperr.CodeNotFound {
		t.Fatalf("already-deleted should be 404, got %v", problem)
	}
}

func TestResolveIdempotentReplay(t *testing.T) {
	created := http.StatusCreated
	body := json.RawMessage(`{"id":"abc","amount":1250000}`)

	stored := func() *model.IdempotencyRecord {
		return &model.IdempotencyRecord{
			RequestHash:    "hash-of-the-original-body",
			ResponseStatus: &created,
			ResponseBody:   body,
		}
	}

	t.Run("same key and same body replays the stored response", func(t *testing.T) {
		replay, problem, err := resolveIdempotentReplay(stored(), "hash-of-the-original-body")
		if err != nil || problem != nil {
			t.Fatalf("expected a replay, got problem=%v err=%v", problem, err)
		}
		if replay.Status != http.StatusCreated {
			t.Errorf("replay should reuse the original status, got %d", replay.Status)
		}
		if string(replay.Body) != string(body) {
			t.Errorf("replay body must be byte-identical\n got: %s\nwant: %s", replay.Body, body)
		}
	})

	t.Run("same key with a different body is rejected", func(t *testing.T) {
		replay, problem, err := resolveIdempotentReplay(stored(), "hash-of-a-different-body")
		if err != nil {
			t.Fatalf("a client mistake is not an internal error: %v", err)
		}
		if replay != nil {
			t.Fatal("must not replay a response belonging to another payload")
		}
		if problem == nil || problem.Code != apperr.CodeIdempotencyReused {
			t.Fatalf("want %s, got %v", apperr.CodeIdempotencyReused, problem)
		}
		if problem.HTTPStatus != http.StatusConflict {
			t.Errorf("want 409, got %d", problem.HTTPStatus)
		}
	})

	t.Run("a committed record with no response is an invariant violation", func(t *testing.T) {
		record := stored()
		record.ResponseStatus = nil
		record.ResponseBody = nil

		replay, problem, err := resolveIdempotentReplay(record, "hash-of-the-original-body")
		if err == nil {
			t.Fatal("expected an error: a committed key must always carry its response")
		}
		if replay != nil || problem != nil {
			t.Errorf("should not produce a replay or a client error, got replay=%v problem=%v", replay, problem)
		}
	})

	t.Run("a record with a status but no body is still incomplete", func(t *testing.T) {
		record := stored()
		record.ResponseBody = nil

		if _, _, err := resolveIdempotentReplay(record, "hash-of-the-original-body"); err == nil {
			t.Fatal("expected an error when the body is missing")
		}
	})
}

func TestHashRequestDistinguishesPayloads(t *testing.T) {
	note := "Pembayaran supplier"
	base := CreateDisbursementInput{
		RecipientName: "Budi Santoso",
		AccountNumber: "1234567890",
		BankCode:      "BCA",
		Amount:        1_250_000,
		Note:          &note,
	}

	baseHash, err := hashRequest(base)
	if err != nil {
		t.Fatalf("hashRequest: %v", err)
	}

	t.Run("identical input hashes identically", func(t *testing.T) {
		sameNote := "Pembayaran supplier"
		same := base
		same.Note = &sameNote

		got, err := hashRequest(same)
		if err != nil {
			t.Fatalf("hashRequest: %v", err)
		}
		if got != baseHash {
			t.Error("the same payload must hash to the same value across requests")
		}
	})

	t.Run("a changed amount changes the hash", func(t *testing.T) {
		changed := base
		changed.Amount = 50_000_000

		got, err := hashRequest(changed)
		if err != nil {
			t.Fatalf("hashRequest: %v", err)
		}
		if got == baseHash {
			t.Error("a different amount must not reuse another payload's response")
		}
	})

	t.Run("a changed recipient changes the hash", func(t *testing.T) {
		changed := base
		changed.RecipientName = "Someone Else"

		got, err := hashRequest(changed)
		if err != nil {
			t.Fatalf("hashRequest: %v", err)
		}
		if got == baseHash {
			t.Error("a different recipient must not reuse another payload's response")
		}
	})

	t.Run("a dropped note changes the hash", func(t *testing.T) {
		changed := base
		changed.Note = nil

		got, err := hashRequest(changed)
		if err != nil {
			t.Fatalf("hashRequest: %v", err)
		}
		if got == baseHash {
			t.Error("removing the note must change the hash")
		}
	})
}

func TestNormalizeFilter(t *testing.T) {
	tests := []struct {
		name      string
		in        model.DisbursementFilter
		wantPage  int
		wantLimit int
	}{
		{"empty filter takes the defaults", model.DisbursementFilter{}, 1, defaultPageSize},
		{"page zero becomes the first page", model.DisbursementFilter{Page: 0, Limit: 10}, 1, 10},
		{"negative page becomes the first page", model.DisbursementFilter{Page: -5, Limit: 10}, 1, 10},
		{"limit above the cap is clamped", model.DisbursementFilter{Page: 1, Limit: 500}, 1, maxPageSize},
		{"limit exactly at the cap is kept", model.DisbursementFilter{Page: 1, Limit: maxPageSize}, 1, maxPageSize},
		{"negative limit takes the default", model.DisbursementFilter{Page: 2, Limit: -1}, 2, defaultPageSize},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := normalizeFilter(test.in)
			if got.Page != test.wantPage {
				t.Errorf("page = %d, want %d", got.Page, test.wantPage)
			}
			if got.Limit != test.wantLimit {
				t.Errorf("limit = %d, want %d", got.Limit, test.wantLimit)
			}
		})
	}
}

func TestNormalizeFilterOffset(t *testing.T) {
	filter := normalizeFilter(model.DisbursementFilter{Page: 3, Limit: 20})

	if filter.Offset() != 40 {
		t.Errorf("page 3 at 20 per page should skip 40 rows, got %d", filter.Offset())
	}
	if normalizeFilter(model.DisbursementFilter{}).Offset() != 0 {
		t.Error("the first page must not skip any rows")
	}
}

func containsStatus(message, status string) bool {
	return len(message) > 0 && len(status) > 0 && (indexOf(message, status) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
