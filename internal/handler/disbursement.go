package handler

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/model"
	"github.com/veryharfan/disbursement/internal/reqctx"
	"github.com/veryharfan/disbursement/internal/response"
	"github.com/veryharfan/disbursement/internal/service"
)

const idempotencyKeyHeader = "Idempotency-Key"

// idempotencyKey rejects a malformed header rather than ignoring it: a client
// whose key generator is broken would otherwise believe it is protected against
// duplicates while it is not. uuid.Nil means the header was absent.
func idempotencyKey(c *gin.Context) (uuid.UUID, error) {
	raw := c.GetHeader(idempotencyKeyHeader)
	if raw == "" {
		return uuid.Nil, nil
	}

	parsed, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, apperr.Validation(apperr.FieldError{
			Field:   idempotencyKeyHeader,
			Message: "must be a valid UUID",
		})
	}
	return parsed, nil
}

type Disbursement struct {
	disbursements *service.DisbursementService
}

func NewDisbursement(disbursements *service.DisbursementService) *Disbursement {
	return &Disbursement{disbursements: disbursements}
}

type createDisbursementRequest struct {
	RecipientName string  `json:"recipient_name" binding:"required,max=150"`
	AccountNumber string  `json:"account_number" binding:"required,numeric,min=6,max=34"`
	BankCode      string  `json:"bank_code" binding:"required,max=20"`
	Amount        int64   `json:"amount" binding:"required,min=10000"`
	Note          *string `json:"note"`
}

type batchCreateRequest struct {
	Disbursements []createDisbursementRequest `json:"disbursements" binding:"required,min=1,max=100"`
}

type updateStatusRequest struct {
	Status string  `json:"status" binding:"required,oneof=APPROVED REJECTED"`
	Note   *string `json:"note"`
}

type listDisbursementsQuery struct {
	Page      int    `form:"page"`
	Limit     int    `form:"limit"`
	Search    string `form:"search"`
	Status    string `form:"status" binding:"omitempty,oneof=PENDING APPROVED REJECTED"`
	DateFrom  string `form:"date_from"`
	DateTo    string `form:"date_to"`
	SortBy    string `form:"sort_by" binding:"omitempty,oneof=created_at amount"`
	SortOrder string `form:"sort_order" binding:"omitempty,oneof=asc desc"`
}

func (h *Disbursement) Create(c *gin.Context) {
	var request createDisbursementRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		slog.WarnContext(c.Request.Context(), "invalid request body", "error", err)
		response.Fail(c, validationError(err))
		return
	}

	actor, ok := reqctx.User(c.Request.Context())
	if !ok {
		slog.ErrorContext(c.Request.Context(), "authenticated user missing from context")
		response.Fail(c, apperr.Unauthorized("Authentication is required"))
		return
	}

	key, err := idempotencyKey(c)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "malformed Idempotency-Key header", "error", err)
		response.Fail(c, err)
		return
	}

	result, err := h.disbursements.Create(c.Request.Context(), request.toInput(), actor, key)
	if err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "create disbursement failed", "error", err)
		response.Fail(c, err)
		return
	}

	if result.Replay != nil {
		response.Replay(c, result.Replay.Status, result.Replay.Body)
		return
	}
	response.Created(c, result.Disbursement)
}

func (h *Disbursement) CreateBatch(c *gin.Context) {
	var request batchCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		slog.WarnContext(c.Request.Context(), "invalid batch request body", "error", err)
		response.Fail(c, validationError(err))
		return
	}

	actor, ok := reqctx.User(c.Request.Context())
	if !ok {
		slog.ErrorContext(c.Request.Context(), "authenticated user missing from context")
		response.Fail(c, apperr.Unauthorized("Authentication is required"))
		return
	}

	items := make([]service.BatchItem, 0, len(request.Disbursements))
	for _, item := range request.Disbursements {
		batchItem := service.BatchItem{Input: item.toInput()}
		if err := validateStruct(item); err != nil {
			if rejection, isAppErr := apperr.From(err); isAppErr {
				batchItem.Rejection = rejection
			}
		}
		items = append(items, batchItem)
	}

	key, err := idempotencyKey(c)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "malformed Idempotency-Key header", "error", err)
		response.Fail(c, err)
		return
	}

	result, err := h.disbursements.CreateBatch(c.Request.Context(), items, actor, key)
	if err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "create disbursement batch failed", "error", err)
		response.Fail(c, err)
		return
	}

	if result.Replay != nil {
		response.Replay(c, result.Replay.Status, result.Replay.Body)
		return
	}
	response.OK(c, result.Items)
}

func (h *Disbursement) List(c *gin.Context) {
	var query listDisbursementsQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		slog.WarnContext(c.Request.Context(), "invalid query parameters", "error", err)
		response.Fail(c, validationError(err))
		return
	}

	filter, err := query.toFilter()
	if err != nil {
		slog.WarnContext(c.Request.Context(), "invalid filter", "error", err)
		response.Fail(c, err)
		return
	}

	list, err := h.disbursements.List(c.Request.Context(), filter)
	if err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "list disbursements failed", "error", err)
		response.Fail(c, err)
		return
	}

	response.List(c, list.Items, response.Meta{
		Page:       list.Page,
		Limit:      list.Limit,
		Total:      list.Total,
		TotalPages: list.TotalPages,
	})
}

func (h *Disbursement) Get(c *gin.Context) {
	id, err := pathUUID(c)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "invalid path parameter", "error", err)
		response.Fail(c, err)
		return
	}

	disbursement, err := h.disbursements.Get(c.Request.Context(), id)
	if err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "get disbursement failed",
			"disbursement_id", id, "error", err)
		response.Fail(c, err)
		return
	}
	response.OK(c, disbursement)
}

func (h *Disbursement) UpdateStatus(c *gin.Context) {
	id, err := pathUUID(c)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "invalid path parameter", "error", err)
		response.Fail(c, err)
		return
	}

	var request updateStatusRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		slog.WarnContext(c.Request.Context(), "invalid request body", "error", err)
		response.Fail(c, validationError(err))
		return
	}

	actor, ok := reqctx.User(c.Request.Context())
	if !ok {
		slog.ErrorContext(c.Request.Context(), "authenticated user missing from context")
		response.Fail(c, apperr.Unauthorized("Authentication is required"))
		return
	}

	updated, err := h.disbursements.UpdateStatus(
		c.Request.Context(), id, model.DisbursementStatus(request.Status), request.Note, actor,
	)
	if err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "update disbursement status failed",
			"disbursement_id", id, "error", err)
		response.Fail(c, err)
		return
	}
	response.OK(c, updated)
}

func (h *Disbursement) Delete(c *gin.Context) {
	id, err := pathUUID(c)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "invalid path parameter", "error", err)
		response.Fail(c, err)
		return
	}

	actor, ok := reqctx.User(c.Request.Context())
	if !ok {
		slog.ErrorContext(c.Request.Context(), "authenticated user missing from context")
		response.Fail(c, apperr.Unauthorized("Authentication is required"))
		return
	}

	if err := h.disbursements.Delete(c.Request.Context(), id, actor); err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "delete disbursement failed",
			"disbursement_id", id, "error", err)
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"message": "Disbursement deleted"})
}

func (r createDisbursementRequest) toInput() service.CreateDisbursementInput {
	return service.CreateDisbursementInput{
		RecipientName: r.RecipientName,
		AccountNumber: r.AccountNumber,
		BankCode:      r.BankCode,
		Amount:        r.Amount,
		Note:          r.Note,
	}
}

func (q listDisbursementsQuery) toFilter() (model.DisbursementFilter, error) {
	filter := model.DisbursementFilter{
		Page:      q.Page,
		Limit:     q.Limit,
		Search:    q.Search,
		Status:    model.DisbursementStatus(q.Status),
		SortBy:    q.SortBy,
		SortOrder: q.SortOrder,
	}

	from, err := parseDate(q.DateFrom, "date_from")
	if err != nil {
		return filter, err
	}
	to, err := parseDate(q.DateTo, "date_to")
	if err != nil {
		return filter, err
	}

	filter.DateFrom = from
	if to != nil {
		endOfDay := to.AddDate(0, 0, 1)
		filter.DateTo = &endOfDay
	}
	return filter, nil
}

func parseDate(value, field string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return nil, apperr.Validation(apperr.FieldError{Field: field, Message: "must be a date in YYYY-MM-DD format"})
	}
	return &parsed, nil
}

func pathUUID(c *gin.Context) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return uuid.Nil, apperr.Validation(apperr.FieldError{Field: "id", Message: "must be a valid UUID"})
	}
	return id, nil
}
