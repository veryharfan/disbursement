package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"log/slog"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/model"
	"github.com/veryharfan/disbursement/internal/response"
	"github.com/veryharfan/disbursement/internal/service"
)

type Audit struct {
	audits *service.AuditService
}

func NewAudit(audits *service.AuditService) *Audit {
	return &Audit{audits: audits}
}

type listAuditLogsQuery struct {
	Page     int    `form:"page"`
	Limit    int    `form:"limit"`
	EntityID string `form:"entity_id"`
	Action   string `form:"action" binding:"omitempty,oneof=created status_changed deleted"`
	DateFrom string `form:"date_from"`
	DateTo   string `form:"date_to"`
}

func (h *Audit) List(c *gin.Context) {
	var query listAuditLogsQuery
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

	list, err := h.audits.List(c.Request.Context(), filter)
	if err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "list audit logs failed", "error", err)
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

func (q listAuditLogsQuery) toFilter() (model.AuditFilter, error) {
	filter := model.AuditFilter{
		Page:   q.Page,
		Limit:  q.Limit,
		Action: model.AuditAction(q.Action),
	}

	if q.EntityID != "" {
		entityID, err := uuid.Parse(q.EntityID)
		if err != nil {
			return filter, apperr.Validation(apperr.FieldError{Field: "entity_id", Message: "must be a valid UUID"})
		}
		filter.EntityID = &entityID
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
