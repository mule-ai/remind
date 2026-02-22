package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/jbutlerdev/remind/internal/models"
	"github.com/jbutlerdev/remind/internal/repository"
	"github.com/jbutlerdev/remind/internal/service"
)

// Request types for JSON unmarshaling
type CreateReminderRequest struct {
	Message          string `json:"message"`
	DateTime         string `json:"datetime"`
	FollowUpDuration string `json:"follow_up_duration"`
	MaxFollowUps     int    `json:"max_follow_ups"`
}

type UpdateReminderRequest struct {
	Message          string `json:"message"`
	DateTime         string `json:"datetime"`
	FollowUpDuration string `json:"follow_up_duration"`
	MaxFollowUps     int    `json:"max_follow_ups"`
	Status           string `json:"status"`
}

type UpdateConfigRequest struct {
	URL     string            `json:"url"`
	Mention string            `json:"mention"`
	Headers map[string]string `json:"headers"`
	Timeout int               `json:"timeout"`
}

// ReminderHandler handles HTTP requests for reminders
type ReminderHandler struct {
	reminderService service.ReminderServiceInterface
	webhookService  service.WebhookServiceInterface
	scheduler       interface {
		ScheduleReminder(reminder *models.Reminder) error
	}
}

// NewReminderHandler creates a new ReminderHandler
func NewReminderHandler(rs service.ReminderServiceInterface, ws service.WebhookServiceInterface, scheduler interface {
	ScheduleReminder(reminder *models.Reminder) error
}) *ReminderHandler {
	return &ReminderHandler{
		reminderService: rs,
		webhookService:  ws,
		scheduler:       scheduler,
	}
}

// HandleReminders handles GET and POST /api/reminders
func (h *ReminderHandler) HandleReminders(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.ListReminders(w, r)
	case http.MethodPost:
		h.CreateReminder(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandleReminder handles GET, PUT, DELETE /api/reminders/{id}
func (h *ReminderHandler) HandleReminder(w http.ResponseWriter, r *http.Request) {
	id := path.Base(r.URL.Path)
	if id == "" || id == "reminders" {
		http.Error(w, "Missing reminder ID", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodGet:
		h.GetReminder(w, r, id)
	case http.MethodPut:
		h.UpdateReminder(w, r, id)
	case http.MethodDelete:
		h.DeleteReminder(w, r, id)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandleConfig handles GET and PUT /api/config
func (h *ReminderHandler) HandleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.GetConfig(w, r)
	case http.MethodPut:
		h.UpdateConfig(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandleFireReminder handles POST /api/reminders/{id}/fire
func (h *ReminderHandler) HandleFireReminder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract ID from path like /api/reminders/{id}/fire
	// Remove /api/reminders/ and /fire
	pathWithoutPrefix := strings.TrimPrefix(r.URL.Path, "/api/reminders/")
	id := strings.TrimSuffix(pathWithoutPrefix, "/fire")
	
	if id == "" || id == "reminders" {
		http.Error(w, "Missing reminder ID", http.StatusBadRequest)
		return
	}

	h.FireReminder(w, r, id)
}

// ListReminders handles GET /api/reminders
func (h *ReminderHandler) ListReminders(w http.ResponseWriter, r *http.Request) {
	// Parse query parameters for filtering
	filters := &repository.ReminderFilters{
		Status:  r.URL.Query().Get("status"),
		Search:  r.URL.Query().Get("search"),
		Limit:   0,
		Offset:  0,
	}

	// Parse after datetime
	if afterStr := r.URL.Query().Get("after"); afterStr != "" {
		after, err := time.Parse(time.RFC3339, afterStr)
		if err == nil {
			filters.After = &after
		}
	}

	// Parse before datetime
	if beforeStr := r.URL.Query().Get("before"); beforeStr != "" {
		before, err := time.Parse(time.RFC3339, beforeStr)
		if err == nil {
			filters.Before = &before
		}
	}

	// Parse limit
	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		if limit, err := strconv.Atoi(limitStr); err == nil && limit > 0 {
			filters.Limit = limit
		}
	}

	// Parse offset
	if offsetStr := r.URL.Query().Get("offset"); offsetStr != "" {
		if offset, err := strconv.Atoi(offsetStr); err == nil && offset > 0 {
			filters.Offset = offset
		}
	}

	// If any filters are set, use filtered query
	if filters.Status != "" || filters.After != nil || filters.Before != nil || filters.Search != "" || filters.Limit > 0 || filters.Offset > 0 {
		reminders, err := h.reminderService.ListRemindersWithFilters(filters)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(reminders); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}

	// No filters - use simple list
	reminders, err := h.reminderService.ListReminders()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(reminders); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// CreateReminder handles POST /api/reminders
func (h *ReminderHandler) CreateReminder(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	var req CreateReminderRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, "Invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	// Validate required fields
	if req.Message == "" {
		writeFieldError(w, "message", "message is required")
		return
	}

	// Parse datetime
	var datetime time.Time
	if req.DateTime != "" {
		datetime, err = time.Parse(time.RFC3339, req.DateTime)
		if err != nil {
			writeFieldError(w, "datetime", "invalid datetime format, use RFC3339 (e.g., 2024-01-15T10:00:00Z)")
			return
		}
	}

	// Validate follow_up_duration format if provided
	if req.FollowUpDuration != "" {
		if validationErr := validateISO8601Duration(req.FollowUpDuration); validationErr != nil {
			writeFieldError(w, "follow_up_duration", validationErr.UserMessage())
			return
		}
	}

	// Validate max_follow_ups (must be -1 for infinite or >= 0)
	if req.MaxFollowUps < -1 {
		writeFieldError(w, "max_follow_ups", "must be -1 (infinite) or >= 0")
		return
	}

	// Create the reminder
	reminder, err := h.reminderService.CreateReminder(req.Message, datetime, req.FollowUpDuration, req.MaxFollowUps)
	if err != nil {
		// Provide specific error messages for common validation failures
		errMsg := err.Error()
		switch {
		case strings.Contains(errMsg, "ISO 8601 duration"):
			writeFieldError(w, "follow_up_duration", "invalid duration format. Use ISO 8601 format like: P1D (1 day), PT1H (1 hour), PT30M (30 minutes), P1W (1 week)")
		case strings.Contains(errMsg, "datetime cannot be in the past"):
			writeFieldError(w, "datetime", "datetime cannot be in the past")
		case strings.Contains(errMsg, "message cannot be empty"):
			writeFieldError(w, "message", "message is required")
		default:
			writeError(w, err.Error(), http.StatusBadRequest)
		}
		return
	}

	// Schedule the reminder if it's in the future
	if h.scheduler != nil && reminder.DateTime.After(time.Now()) {
		if err := h.scheduler.ScheduleReminder(reminder); err != nil {
			// Log but don't fail - reminder is created, just not scheduled
			log.Printf("Warning: Failed to schedule reminder %s: %v", reminder.ID, err)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(reminder); err != nil {
		writeError(w, err.Error(), http.StatusInternalServerError)
	}
}

// GetReminder handles GET /api/reminders/{id}
func (h *ReminderHandler) GetReminder(w http.ResponseWriter, r *http.Request, id string) {
	reminder, err := h.reminderService.GetReminder(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if reminder == nil {
		http.Error(w, "Reminder not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(reminder); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// UpdateReminder handles PUT /api/reminders/{id}
func (h *ReminderHandler) UpdateReminder(w http.ResponseWriter, r *http.Request, id string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	var req UpdateReminderRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "Invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	// Get existing reminder to preserve fields not being updated
	existing, err := h.reminderService.GetReminder(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if existing == nil {
		http.Error(w, "Reminder not found", http.StatusNotFound)
		return
	}

	// Use existing values if not provided in request
	message := req.Message
	if message == "" {
		message = existing.Message
	}

	var datetime time.Time
	if req.DateTime != "" {
		datetime, err = time.Parse(time.RFC3339, req.DateTime)
		if err != nil {
			http.Error(w, `{"error": "invalid datetime format, use RFC3339"}`, http.StatusBadRequest)
			return
		}
	} else {
		datetime = existing.DateTime
	}

	followUpDuration := req.FollowUpDuration
	if followUpDuration == "" {
		followUpDuration = existing.FollowUpDuration
	}

	maxFollowUps := req.MaxFollowUps
	if maxFollowUps == 0 && req.MaxFollowUps == 0 {
		// 0 could mean "no change" or "set to 0" - check if it was explicitly set
		// For now, keep existing if not provided
		maxFollowUps = existing.MaxFollowUps
	}

	// Validate follow_up_duration format if provided
	if followUpDuration != "" {
		if err := validateISO8601Duration(followUpDuration); err != nil {
			http.Error(w, `{"error": "invalid follow_up_duration format: `+err.Error()+`"}`, http.StatusBadRequest)
			return
		}
	}

	// Validate max_follow_ups (must be -1 for infinite or >= 0)
	if maxFollowUps < -1 {
		http.Error(w, `{"error": "max_follow_ups must be -1 (infinite) or >= 0"}`, http.StatusBadRequest)
		return
	}

	// Update the reminder
	reminder, err := h.reminderService.UpdateReminder(id, message, datetime, followUpDuration, maxFollowUps)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Handle status update if provided
	if req.Status != "" {
		if err := h.reminderService.UpdateReminderStatus(id, req.Status); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Refresh the reminder to get updated status
		reminder, err = h.reminderService.GetReminder(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(reminder); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// DeleteReminder handles DELETE /api/reminders/{id}
func (h *ReminderHandler) DeleteReminder(w http.ResponseWriter, r *http.Request, id string) {
	err := h.reminderService.DeleteReminder(id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// GetConfig handles GET /api/config
func (h *ReminderHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
	config := h.webhookService.GetConfig()
	if config == nil {
		http.Error(w, "Config not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(config); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// UpdateConfig handles PUT /api/config
func (h *ReminderHandler) UpdateConfig(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	var req UpdateConfigRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "Invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	// Validate URL
	if req.URL != "" && !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
		http.Error(w, `{"error": "URL must start with http:// or https://"}`, http.StatusBadRequest)
		return
	}

	config := &models.WebhookConfig{
		URL:     req.URL,
		Mention: req.Mention,
		Headers: req.Headers,
		Timeout: req.Timeout,
	}

	if err := h.webhookService.UpdateConfig(config); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(config); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// FireReminder handles POST /api/reminders/{id}/fire
func (h *ReminderHandler) FireReminder(w http.ResponseWriter, r *http.Request, id string) {
	// Get the reminder
	reminder, err := h.reminderService.GetReminder(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if reminder == nil {
		http.Error(w, "Reminder not found", http.StatusNotFound)
		return
	}

	// Send webhook
	if err := h.webhookService.SendReminder(reminder.Message); err != nil {
		http.Error(w, "Failed to send webhook: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Update reminder status to fired
	if err := h.reminderService.UpdateReminderStatus(id, models.StatusFired); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Handle follow-up if configured
	if reminder.HasFollowUp() && reminder.ShouldContinueFollowUp() {
		// Calculate next follow-up from NOW (not from original scheduled time)
		// This ensures correct timing even if reminder fires late
		nextTime, err := h.reminderService.GetNextFollowUpTime(reminder.FollowUpDuration, time.Now())
		if err == nil {
			// Calculate remaining follow-ups for the new reminder
			// If max=-1 (infinite), keep -1; otherwise subtract current count from max
			remainingMax := reminder.MaxFollowUps
			if remainingMax != -1 {
				remainingMax = remainingMax - reminder.FollowUpCount - 1
			}

			// Create follow-up reminder (starts with FollowUpCount: 0)
			_, err = h.reminderService.CreateReminder(
				reminder.Message,
				nextTime,
				reminder.FollowUpDuration,
				remainingMax,
			)
			// Note: We don't need to update any follow-up count on the old reminder
			// because the new reminder starts fresh at 0
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

// validateISO8601Duration validates that a string is a valid ISO 8601 duration format
// Valid formats: P[n]D, PT[n]H, PT[n]M, PT[n]S, P[n]DT[n]H, etc.
// Examples: P1D, PT1H, PT30M, P1DT1H30M
func validateISO8601Duration(duration string) *ValidationError {
	if duration == "" {
		return nil // empty is allowed (defaults will be applied)
	}

	// Must start with P
	if !strings.HasPrefix(duration, "P") {
		return &ValidationError{
			message:     "must start with 'P'",
			userMessage: "duration must start with 'P' (e.g., P1D, PT1H, P1W)",
		}
	}

	// Simple validation: check for valid ISO 8601 duration pattern
	// P[n]Y[n]M[n]DT[n]H[n]M[n]S
	if len(duration) < 2 {
		return &ValidationError{
			message:     "invalid format",
			userMessage: "duration is too short (e.g., P1D, PT1H)",
		}
	}

	hasT := strings.Contains(duration, "T")
	hasDate := false
	hasTime := false

	// Check for valid date part (before T if present)
	datePart := duration[1:] // skip 'P'
	if hasT {
		datePart = duration[1:strings.Index(duration, "T")]
	}

	// Date part can contain Y, M, D, W
	if datePart != "" {
		for _, char := range datePart {
			if char == 'Y' || char == 'M' || char == 'D' || char == 'W' {
				hasDate = true
			}
		}
		// Validate that it only contains numbers and valid letters
		for _, char := range datePart {
			if !((char >= '0' && char <= '9') || char == 'Y' || char == 'M' || char == 'D' || char == 'W' || char == '.') {
				return &ValidationError{
					message:     "invalid character in date part",
					userMessage: fmt.Sprintf("invalid character '%c' in duration. Use: Y (years), M (months), D (days), W (weeks)", char),
				}
			}
		}
	}

	// Check for valid time part (after T if present)
	if hasT {
		timePart := duration[strings.Index(duration, "T")+1:]
		if timePart == "" {
			return &ValidationError{
				message:     "T found but no time components",
				userMessage: "time designator 'T' must be followed by time components (H, M, S)",
			}
		}
		for _, char := range timePart {
			if char == 'H' || char == 'M' || char == 'S' {
				hasTime = true
			}
		}
		// Validate that it only contains numbers and valid letters
		for _, char := range timePart {
			if !((char >= '0' && char <= '9') || char == 'H' || char == 'M' || char == 'S' || char == '.') {
				return &ValidationError{
					message:     "invalid character in time part",
					userMessage: fmt.Sprintf("invalid character '%c' in time part. Use: H (hours), M (minutes), S (seconds)", char),
				}
			}
		}
	}

	// Must have at least date or time component
	if !hasDate && !hasTime {
		return &ValidationError{
			message:     "must contain at least one date or time component",
			userMessage: "duration must have at least one component: days (D), weeks (W), hours (H), minutes (M), or seconds (S)",
		}
	}

	return nil
}

// ValidationError is a custom error type for validation errors
type ValidationError struct {
	message     string
	userMessage string
}

func (e *ValidationError) Error() string {
	return e.message
}

// UserMessage returns a user-friendly error message
func (e *ValidationError) UserMessage() string {
	if e.userMessage != "" {
		return e.userMessage
	}
	return e.message
}

// writeError writes a JSON error response
func writeError(w http.ResponseWriter, message string, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

// writeFieldError writes a field-specific JSON error response
func writeFieldError(w http.ResponseWriter, field string, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	json.NewEncoder(w).Encode(map[string]string{
		"field":   field,
		"error":   message,
		"example": getFieldExample(field),
	})
}

// getFieldExample returns an example value for the field
func getFieldExample(field string) string {
	switch field {
	case "follow_up_duration":
		return "P1D (1 day), PT1H (1 hour), PT30M (30 minutes), P1W (1 week), P1DT2H (1 day 2 hours)"
	case "datetime":
		return "2024-01-15T10:00:00Z"
	case "max_follow_ups":
		return "-1 (infinite), 0 (none), 5 (max 5 follow-ups)"
	default:
		return ""
	}
}