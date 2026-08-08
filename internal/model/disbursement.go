package model

import (
	"time"

	"github.com/google/uuid"
)

type DisbursementStatus string

const (
	StatusPending  DisbursementStatus = "PENDING"
	StatusApproved DisbursementStatus = "APPROVED"
	StatusRejected DisbursementStatus = "REJECTED"
)

const (
	MinimumAmount      = 10_000
	HighAmount         = 5_000_000
	StandardAdminFee   = 2_500
	HighAmountAdminFee = 5_000
)

func (s DisbursementStatus) IsFinal() bool {
	return s == StatusApproved || s == StatusRejected
}

func (s DisbursementStatus) IsValidTarget() bool {
	return s == StatusApproved || s == StatusRejected
}

func CalculateAdminFee(amount int64) int64 {
	if amount >= HighAmount {
		return HighAmountAdminFee
	}
	return StandardAdminFee
}

type Disbursement struct {
	ID            uuid.UUID
	RecipientName string
	AccountNumber string
	BankCode      string
	Amount        int64
	AdminFee      int64
	Note          *string
	AdminNote     *string
	Status        DisbursementStatus
	CreatedBy     uuid.UUID
	ApprovedBy    *uuid.UUID
	CreatedAt     time.Time
	UpdatedAt     time.Time
	DeletedAt     *time.Time
}

type DisbursementFilter struct {
	Page      int
	Limit     int
	Search    string
	Status    DisbursementStatus
	DateFrom  *time.Time
	DateTo    *time.Time
	SortBy    string
	SortOrder string
}

func (f DisbursementFilter) Offset() int {
	return (f.Page - 1) * f.Limit
}
