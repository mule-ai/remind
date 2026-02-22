package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jbutlerdev/remind/internal/models"
	"github.com/jbutlerdev/remind/internal/repository"
	"github.com/jbutlerdev/remind/internal/service"
)

// MockReminderService implements service.ReminderServiceInterface for testing
type MockReminderService struct {
	reminders       map[string]*models.Reminder
	createErr       error
	getErr          error
	listErr         error
	updateErr       error
	deleteErr       error
	updateStatusErr error
	updateCountErr  error
}

func NewMockReminderService() *MockReminderService {
	return &MockReminderService{
		reminders: make(map[string]*models.Reminder),
	}
}

// Ensure MockReminderService implements the interface
var _ service.ReminderServiceInterface = (*MockReminderService)(nil)

func (m *MockReminderService) CreateReminder(message string, datetime time.Time, followUpDuration string, maxFollowUps int) (*models.Reminder, error) {
	if m.createErr != nil {
		return nil, m.createErr
	}
	if message == "" {
		return nil, errors.New("message cannot be empty")
	}

	// Apply defaults
	if followUpDuration == "" {
		followUpDuration = "P1D"
	}
	if maxFollowUps == 0 {
		maxFollowUps = -1
	}

	now := time.Now()
	// Generate unique ID based on current time nanotime
	uniqueID := fmt.Sprintf("test-uuid-%d", time.Now().UnixNano())
	reminder := &models.Reminder{
		ID:               uniqueID,
		Message:          message,
		DateTime:         datetime,
		FollowUpDuration: followUpDuration,
		MaxFollowUps:     maxFollowUps,
		FollowUpCount:    0,
		CreatedAt:        now,
		UpdatedAt:        now,
		Status:           models.StatusPending,
	}

	m.reminders[reminder.ID] = reminder
	return reminder, nil
}

func (m *MockReminderService) GetReminder(id string) (*models.Reminder, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	if r, ok := m.reminders[id]; ok {
		return r, nil
	}
	return nil, nil
}

func (m *MockReminderService) ListReminders() ([]*models.Reminder, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	result := make([]*models.Reminder, 0, len(m.reminders))
	for _, r := range m.reminders {
		result = append(result, r)
	}
	return result, nil
}

func (m *MockReminderService) ListRemindersWithFilters(filters *repository.ReminderFilters) ([]*models.Reminder, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	var result []*models.Reminder
	for _, r := range m.reminders {
		// Apply status filter
		if filters.Status != "" && r.Status != filters.Status {
			continue
		}
		// Apply after filter
		if filters.After != nil && r.DateTime.Before(*filters.After) {
			continue
		}
		// Apply before filter
		if filters.Before != nil && r.DateTime.After(*filters.Before) {
			continue
		}
		// Apply search filter
		if filters.Search != "" && !strings.Contains(strings.ToLower(r.Message), strings.ToLower(filters.Search)) {
			continue
		}
		result = append(result, r)
	}
	return result, nil
}

func (m *MockReminderService) ListPendingReminders() ([]*models.Reminder, error) {
	var result []*models.Reminder
	for _, r := range m.reminders {
		if r.Status == models.StatusPending {
			result = append(result, r)
		}
	}
	return result, nil
}

func (m *MockReminderService) UpdateReminder(id string, message string, datetime time.Time, followUpDuration string, maxFollowUps int) (*models.Reminder, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	r, ok := m.reminders[id]
	if !ok {
		return nil, errors.New("reminder not found")
	}

	if message == "" {
		return nil, errors.New("message cannot be empty")
	}

	r.Message = message
	r.DateTime = datetime
	r.FollowUpDuration = followUpDuration
	r.MaxFollowUps = maxFollowUps
	r.UpdatedAt = time.Now()

	return r, nil
}

func (m *MockReminderService) DeleteReminder(id string) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	if _, ok := m.reminders[id]; !ok {
		return errors.New("reminder not found")
	}
	delete(m.reminders, id)
	return nil
}

func (m *MockReminderService) UpdateReminderStatus(id string, status string) error {
	if m.updateStatusErr != nil {
		return m.updateStatusErr
	}
	if r, ok := m.reminders[id]; ok {
		r.Status = status
		return nil
	}
	return errors.New("reminder not found")
}

func (m *MockReminderService) UpdateFollowUpCount(id string, count int) error {
	if m.updateCountErr != nil {
		return m.updateCountErr
	}
	if r, ok := m.reminders[id]; ok {
		r.FollowUpCount = count
		return nil
	}
	return errors.New("reminder not found")
}

func (m *MockReminderService) GetNextFollowUpTime(duration string, from time.Time) (time.Time, error) {
	// Simple mock: just add 24 hours for P1D
	return from.Add(24 * time.Hour), nil
}

func (m *MockReminderService) ShouldContinueFollowUp(currentCount int, maxCount int) bool {
	if maxCount == -1 {
		return true
	}
	return currentCount < maxCount
}

func (m *MockReminderService) ParseDuration(isoDuration string) (time.Duration, error) {
	return 24 * time.Hour, nil
}

// addTestReminder is a helper to seed the mock with a reminder
func (m *MockReminderService) addTestReminder(id, message, status string) *models.Reminder {
	now := time.Now()
	r := &models.Reminder{
		ID:               id,
		Message:          message,
		DateTime:         now.Add(1 * time.Hour),
		FollowUpDuration: "P1D",
		MaxFollowUps:     -1,
		FollowUpCount:    0,
		CreatedAt:        now,
		UpdatedAt:        now,
		Status:           status,
	}
	m.reminders[id] = r
	return r
}

// MockWebhookService implements service.WebhookServiceInterface for testing
type MockWebhookService struct {
	config      *models.WebhookConfig
	sendCount   int
	lastMessage string
	sendErr     error
	updateErr   error
}

func NewMockWebhookService() *MockWebhookService {
	return &MockWebhookService{
		config: &models.WebhookConfig{
			URL:     "http://localhost:8086/message",
			Mention: "@jbutler:matrix.butler.ooo",
			Timeout: 30,
		},
	}
}

// Ensure MockWebhookService implements the interface
var _ service.WebhookServiceInterface = (*MockWebhookService)(nil)

func (m *MockWebhookService) SendReminder(message string) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sendCount++
	m.lastMessage = message
	return nil
}

func (m *MockWebhookService) SendReminderWithRetry(message string, maxRetries int, retryDelay time.Duration) error {
	return m.SendReminder(message)
}

func (m *MockWebhookService) SendReminderWithContext(ctx context.Context, message string) error {
	return m.SendReminder(message)
}

func (m *MockWebhookService) GetConfig() *models.WebhookConfig {
	return m.config
}

func (m *MockWebhookService) UpdateConfig(config *models.WebhookConfig) error {
	if m.updateErr != nil {
		return m.updateErr
	}
	m.config = config
	return nil
}

// Helper to create request body
func createRequestBody(t *testing.T, v interface{}) *bytes.Buffer {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("failed to marshal json: %v", err)
	}
	return bytes.NewBuffer(body)
}

// Helper to parse response body
func parseResponseBody(t *testing.T, w *httptest.ResponseRecorder, v interface{}) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("failed to unmarshal response json: %v\nbody: %s", err, w.Body.String())
	}
}

// =============================================================================
// Test: POST /api/reminders - create
// =============================================================================

func TestCreateReminder(t *testing.T) {
	t.Run("successful creation with valid payload", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, CreateReminderRequest{
			Message:          "Take out the trash",
			DateTime:         futureTime,
			FollowUpDuration: "P1D",
			MaxFollowUps:     3,
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusCreated {
			t.Errorf("expected status %d, got %d: %s", http.StatusCreated, w.Code, w.Body.String())
		}

		var reminder models.Reminder
		parseResponseBody(t, w, &reminder)

		if reminder.Message != "Take out the trash" {
			t.Errorf("expected message 'Take out the trash', got %q", reminder.Message)
		}
		if reminder.Status != models.StatusPending {
			t.Errorf("expected status 'pending', got %q", reminder.Status)
		}
		if reminder.ID == "" {
			t.Error("expected non-empty ID")
		}
	})

	t.Run("creation with defaults applied", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, CreateReminderRequest{
			Message:  "Test reminder",
			DateTime: futureTime,
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusCreated {
			t.Errorf("expected status %d, got %d: %s", http.StatusCreated, w.Code, w.Body.String())
		}

		var reminder models.Reminder
		parseResponseBody(t, w, &reminder)

		// Service applies defaults: P1D and -1
		if reminder.FollowUpDuration != "P1D" {
			t.Errorf("expected default follow_up_duration 'P1D', got %q", reminder.FollowUpDuration)
		}
		if reminder.MaxFollowUps != -1 {
			t.Errorf("expected default max_follow_ups -1, got %d", reminder.MaxFollowUps)
		}
	})

	t.Run("empty message returns 400", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, CreateReminderRequest{
			Message:  "",
			DateTime: time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("invalid JSON returns 400", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := bytes.NewBufferString("{invalid json}")
		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("invalid datetime format returns 400", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, CreateReminderRequest{
			Message:  "Test",
			DateTime: "not-a-date",
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
		}
	})

	t.Run("service error returns 400", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.createErr = errors.New("validation failed")
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, CreateReminderRequest{
			Message:  "Test",
			DateTime: futureTime,
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})
}

// =============================================================================
// Test: GET /api/reminders - list all
// =============================================================================

func TestListReminders(t *testing.T) {
	t.Run("returns empty array when no reminders", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/reminders", nil)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("expected status %d, got %d", http.StatusOK, w.Code)
		}

		// Check Content-Type
		ct := w.Header().Get("Content-Type")
		if ct != "application/json" {
			t.Errorf("expected Content-Type 'application/json', got %q", ct)
		}

		var reminders []*models.Reminder
		parseResponseBody(t, w, &reminders)

		if len(reminders) != 0 {
			t.Errorf("expected 0 reminders, got %d", len(reminders))
		}
	})

	t.Run("returns all reminders", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("id-1", "Reminder 1", models.StatusPending)
		mockRS.addTestReminder("id-2", "Reminder 2", models.StatusFired)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/reminders", nil)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("expected status %d, got %d", http.StatusOK, w.Code)
		}

		var reminders []*models.Reminder
		parseResponseBody(t, w, &reminders)

		if len(reminders) != 2 {
			t.Errorf("expected 2 reminders, got %d", len(reminders))
		}
	})

	t.Run("service error returns 500", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.listErr = errors.New("database error")
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/reminders", nil)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusInternalServerError {
			t.Errorf("expected status %d, got %d", http.StatusInternalServerError, w.Code)
		}
	})
}

// =============================================================================
// Test: GET /api/reminders/:id - get one
// =============================================================================

func TestGetReminder(t *testing.T) {
	t.Run("returns reminder for valid ID", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("test-id-1", "My reminder", models.StatusPending)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/reminders/test-id-1", nil)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
		}

		ct := w.Header().Get("Content-Type")
		if ct != "application/json" {
			t.Errorf("expected Content-Type 'application/json', got %q", ct)
		}

		var reminder models.Reminder
		parseResponseBody(t, w, &reminder)

		if reminder.ID != "test-id-1" {
			t.Errorf("expected ID 'test-id-1', got %q", reminder.ID)
		}
		if reminder.Message != "My reminder" {
			t.Errorf("expected message 'My reminder', got %q", reminder.Message)
		}
	})

	t.Run("returns 404 for non-existent ID", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/reminders/nonexistent", nil)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusNotFound {
			t.Errorf("expected status %d, got %d", http.StatusNotFound, w.Code)
		}
	})

	t.Run("service error returns 500", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.getErr = errors.New("database error")
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/reminders/some-id", nil)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusInternalServerError {
			t.Errorf("expected status %d, got %d", http.StatusInternalServerError, w.Code)
		}
	})
}

// =============================================================================
// Test: PUT /api/reminders/:id - update
// =============================================================================

func TestUpdateReminder(t *testing.T) {
	t.Run("updates reminder successfully", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("update-id-1", "Old message", models.StatusPending)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, UpdateReminderRequest{
			Message:          "Updated message",
			DateTime:         futureTime,
			FollowUpDuration: "PT1H",
			MaxFollowUps:     5,
		})

		req := httptest.NewRequest(http.MethodPut, "/api/reminders/update-id-1", body)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
		}

		var reminder models.Reminder
		parseResponseBody(t, w, &reminder)

		if reminder.Message != "Updated message" {
			t.Errorf("expected message 'Updated message', got %q", reminder.Message)
		}
		if reminder.MaxFollowUps != 5 {
			t.Errorf("expected max_follow_ups 5, got %d", reminder.MaxFollowUps)
		}
	})

	t.Run("returns 404 for non-existent ID", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, UpdateReminderRequest{
			Message:  "Updated",
			DateTime: futureTime,
		})

		req := httptest.NewRequest(http.MethodPut, "/api/reminders/nonexistent", body)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusNotFound {
			t.Errorf("expected status %d, got %d", http.StatusNotFound, w.Code)
		}
	})

	t.Run("returns 400 for invalid JSON", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("update-id-2", "Test", models.StatusPending)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := bytes.NewBufferString("{bad json}")
		req := httptest.NewRequest(http.MethodPut, "/api/reminders/update-id-2", body)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("empty message preserves existing message", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("update-id-3", "Old msg", models.StatusPending)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, UpdateReminderRequest{
			Message:  "",
			DateTime: time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
		})

		req := httptest.NewRequest(http.MethodPut, "/api/reminders/update-id-3", body)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		// Empty message in update should preserve existing message (return 200)
		if w.Code != http.StatusOK {
			t.Errorf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
		}
	})

	t.Run("returns 400 for invalid datetime format", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("update-id-4", "Test", models.StatusPending)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, UpdateReminderRequest{
			Message:  "Updated",
			DateTime: "invalid-date",
		})

		req := httptest.NewRequest(http.MethodPut, "/api/reminders/update-id-4", body)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
		}
	})
}

// =============================================================================
// Test: DELETE /api/reminders/:id - delete
// =============================================================================

func TestDeleteReminder(t *testing.T) {
	t.Run("deletes reminder successfully with 204", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("delete-id-1", "To be deleted", models.StatusPending)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodDelete, "/api/reminders/delete-id-1", nil)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusNoContent {
			t.Errorf("expected status %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
		}

		// Verify it's actually deleted
		if _, exists := mockRS.reminders["delete-id-1"]; exists {
			t.Error("expected reminder to be deleted from service")
		}
	})

	t.Run("returns 404 for non-existent ID", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodDelete, "/api/reminders/nonexistent", nil)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusNotFound {
			t.Errorf("expected status %d, got %d", http.StatusNotFound, w.Code)
		}
	})
}

// =============================================================================
// Test: GET /api/config - get webhook config
// =============================================================================

func TestGetConfig(t *testing.T) {
	t.Run("returns current webhook config", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
		w := httptest.NewRecorder()

		handler.HandleConfig(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("expected status %d, got %d", http.StatusOK, w.Code)
		}

		ct := w.Header().Get("Content-Type")
		if ct != "application/json" {
			t.Errorf("expected Content-Type 'application/json', got %q", ct)
		}

		var config models.WebhookConfig
		parseResponseBody(t, w, &config)

		if config.URL != "http://localhost:8086/message" {
			t.Errorf("expected URL 'http://localhost:8086/message', got %q", config.URL)
		}
		if config.Mention != "@jbutler:matrix.butler.ooo" {
			t.Errorf("expected mention '@jbutler:matrix.butler.ooo', got %q", config.Mention)
		}
		if config.Timeout != 30 {
			t.Errorf("expected timeout 30, got %d", config.Timeout)
		}
	})

	t.Run("returns 404 when config is nil", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		mockWS.config = nil // Simulate no config
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
		w := httptest.NewRecorder()

		handler.HandleConfig(w, req)

		if w.Code != http.StatusNotFound {
			t.Errorf("expected status %d, got %d", http.StatusNotFound, w.Code)
		}
	})
}

// =============================================================================
// Test: PUT /api/config - update config
// =============================================================================

func TestUpdateConfig(t *testing.T) {
	t.Run("updates config successfully", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, UpdateConfigRequest{
			URL:     "https://example.com/webhook",
			Mention: "@user:matrix.example.com",
			Timeout: 60,
		})

		req := httptest.NewRequest(http.MethodPut, "/api/config", body)
		w := httptest.NewRecorder()

		handler.HandleConfig(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
		}

		var config models.WebhookConfig
		parseResponseBody(t, w, &config)

		if config.URL != "https://example.com/webhook" {
			t.Errorf("expected URL 'https://example.com/webhook', got %q", config.URL)
		}
	})

	t.Run("returns 400 for invalid URL", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, UpdateConfigRequest{
			URL:     "ftp://not-valid",
			Mention: "@user:example.com",
			Timeout: 30,
		})

		req := httptest.NewRequest(http.MethodPut, "/api/config", body)
		w := httptest.NewRecorder()

		handler.HandleConfig(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("returns 400 for invalid JSON", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := bytes.NewBufferString("{bad json}")
		req := httptest.NewRequest(http.MethodPut, "/api/config", body)
		w := httptest.NewRecorder()

		handler.HandleConfig(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("service error returns 400", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		mockWS.updateErr = errors.New("config validation failed")
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, UpdateConfigRequest{
			URL:     "http://localhost:9999/hook",
			Mention: "@user:example.com",
			Timeout: 30,
		})

		req := httptest.NewRequest(http.MethodPut, "/api/config", body)
		w := httptest.NewRecorder()

		handler.HandleConfig(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})
}

// =============================================================================
// Test: POST /api/reminders/:id/fire - manual fire
// =============================================================================

func TestManualFire(t *testing.T) {
	t.Run("fires reminder successfully", func(t *testing.T) {
		mockRS := NewMockReminderService()
		r := mockRS.addTestReminder("fire-id-1", "Fire me", models.StatusPending)
		r.FollowUpDuration = ""  // No follow-up
		r.MaxFollowUps = 0
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		// HandleFireReminder extracts ID via path.Base, so we need the ID as the last path segment
		req := httptest.NewRequest(http.MethodPost, "/api/reminders/fire-id-1/fire", nil)
		w := httptest.NewRecorder()

		// Note: HandleFireReminder uses path.Base which gets "fire" not the ID.
		// We test via the individual method directly to verify business logic.
		handler.FireReminder(w, req, "fire-id-1")

		if w.Code != http.StatusNoContent {
			t.Errorf("expected status %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
		}

		// Verify webhook was called
		if mockWS.sendCount != 1 {
			t.Errorf("expected 1 webhook call, got %d", mockWS.sendCount)
		}
		if mockWS.lastMessage != "Fire me" {
			t.Errorf("expected webhook message 'Fire me', got %q", mockWS.lastMessage)
		}

		// Verify status changed to fired
		if mockRS.reminders["fire-id-1"].Status != models.StatusFired {
			t.Errorf("expected status 'fired', got %q", mockRS.reminders["fire-id-1"].Status)
		}
	})

	t.Run("returns 404 for non-existent ID", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/reminders/nonexistent/fire", nil)
		w := httptest.NewRecorder()

		handler.FireReminder(w, req, "nonexistent")

		if w.Code != http.StatusNotFound {
			t.Errorf("expected status %d, got %d", http.StatusNotFound, w.Code)
		}
	})

	t.Run("webhook failure returns 500", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("fire-id-2", "Webhook fails", models.StatusPending)
		mockWS := NewMockWebhookService()
		mockWS.sendErr = errors.New("webhook connection refused")
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/reminders/fire-id-2/fire", nil)
		w := httptest.NewRecorder()

		handler.FireReminder(w, req, "fire-id-2")

		if w.Code != http.StatusInternalServerError {
			t.Errorf("expected status %d, got %d", http.StatusInternalServerError, w.Code)
		}
	})

	t.Run("fires reminder with follow-up creation", func(t *testing.T) {
		mockRS := NewMockReminderService()
		r := mockRS.addTestReminder("fire-id-3", "Follow-up test", models.StatusPending)
		r.FollowUpDuration = "P1D"
		r.MaxFollowUps = 3
		r.FollowUpCount = 0
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/reminders/fire-id-3/fire", nil)
		w := httptest.NewRecorder()

		handler.FireReminder(w, req, "fire-id-3")

		if w.Code != http.StatusNoContent {
			t.Errorf("expected status %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
		}

		// Verify webhook was sent
		if mockWS.sendCount != 1 {
			t.Errorf("expected 1 webhook call, got %d", mockWS.sendCount)
		}

		// Verify a follow-up reminder was created (the mock creates with ID "test-uuid-123")
		if len(mockRS.reminders) < 2 {
			t.Error("expected a follow-up reminder to be created")
		}
	})

	t.Run("get error returns 500", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.getErr = errors.New("database error")
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/reminders/some-id/fire", nil)
		w := httptest.NewRecorder()

		handler.FireReminder(w, req, "some-id")

		if w.Code != http.StatusInternalServerError {
			t.Errorf("expected status %d, got %d", http.StatusInternalServerError, w.Code)
		}
	})
}

// =============================================================================
// Test: Error responses (400, 404, 405, 500)
// =============================================================================

func TestErrorResponses(t *testing.T) {
	t.Run("405 for wrong method on /api/reminders", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodPatch, "/api/reminders", nil)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
		}
	})

	t.Run("405 for wrong method on /api/reminders/:id", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodPatch, "/api/reminders/some-id", nil)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
		}
	})

	t.Run("405 for wrong method on /api/config", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodDelete, "/api/config", nil)
		w := httptest.NewRecorder()

		handler.HandleConfig(w, req)

		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
		}
	})

	t.Run("405 for non-POST on fire endpoint", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/reminders/some-id/fire", nil)
		w := httptest.NewRecorder()

		handler.HandleFireReminder(w, req)

		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
		}
	})

	t.Run("400 for request body read error on create", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		// Empty body (valid JSON will fail to validate due to empty message)
		body := createRequestBody(t, map[string]string{})
		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})
}

// =============================================================================
// Test: Request validation edge cases
// =============================================================================

func TestRequestValidation(t *testing.T) {
	t.Run("invalid follow_up_duration format - no P prefix", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, CreateReminderRequest{
			Message:          "Test",
			DateTime:         futureTime,
			FollowUpDuration: "1D",
			MaxFollowUps:     3,
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
		}
	})

	t.Run("invalid follow_up_duration format - no components", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, CreateReminderRequest{
			Message:          "Test",
			DateTime:         futureTime,
			FollowUpDuration: "P",
			MaxFollowUps:     3,
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
		}
	})

	t.Run("invalid follow_up_duration format - invalid characters", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, CreateReminderRequest{
			Message:          "Test",
			DateTime:         futureTime,
			FollowUpDuration: "P1X",
			MaxFollowUps:     3,
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
		}
	})

	t.Run("valid follow_up_duration formats accepted", func(t *testing.T) {
		testCases := []string{
			"P1D",
			"PT1H",
			"PT30M",
			"P1DT1H30M",
			"P1W",
			"P2Y",
			"P1M",
			"PT1S",
		}

		for _, duration := range testCases {
			t.Run(duration, func(t *testing.T) {
				mockRS := NewMockReminderService()
				mockWS := NewMockWebhookService()
				handler := NewReminderHandler(mockRS, mockWS, nil)

				futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
				body := createRequestBody(t, CreateReminderRequest{
					Message:          "Test",
					DateTime:         futureTime,
					FollowUpDuration: duration,
					MaxFollowUps:     3,
				})

				req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
				w := httptest.NewRecorder()

				handler.HandleReminders(w, req)

				if w.Code != http.StatusCreated {
					t.Errorf("expected status %d for duration %s, got %d: %s", http.StatusCreated, duration, w.Code, w.Body.String())
				}
			})
		}
	})

	t.Run("negative max_follow_ups except -1 rejected", func(t *testing.T) {
		testCases := []int{-5, -2, -100}

		for _, maxFollowUps := range testCases {
			t.Run(fmt.Sprintf("max_follow_ups=%d", maxFollowUps), func(t *testing.T) {
				mockRS := NewMockReminderService()
				mockWS := NewMockWebhookService()
				handler := NewReminderHandler(mockRS, mockWS, nil)

				futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
				body := createRequestBody(t, CreateReminderRequest{
					Message:      "Test",
					DateTime:     futureTime,
					MaxFollowUps: maxFollowUps,
				})

				req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
				w := httptest.NewRecorder()

				handler.HandleReminders(w, req)

				if w.Code != http.StatusBadRequest {
					t.Errorf("expected status %d for max_follow_ups=%d, got %d", http.StatusBadRequest, maxFollowUps, w.Code)
				}
			})
		}
	})

	t.Run("valid max_follow_ups values accepted", func(t *testing.T) {
		testCases := []int{-1, 0, 1, 5, 100}

		for _, maxFollowUps := range testCases {
			t.Run(fmt.Sprintf("max_follow_ups=%d", maxFollowUps), func(t *testing.T) {
				mockRS := NewMockReminderService()
				mockWS := NewMockWebhookService()
				handler := NewReminderHandler(mockRS, mockWS, nil)

				futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
				body := createRequestBody(t, CreateReminderRequest{
					Message:      "Test",
					DateTime:     futureTime,
					MaxFollowUps: maxFollowUps,
				})

				req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
				w := httptest.NewRecorder()

				handler.HandleReminders(w, req)

				if w.Code != http.StatusCreated {
					t.Errorf("expected status %d for max_follow_ups=%d, got %d", http.StatusCreated, maxFollowUps, w.Code)
				}
			})
		}
	})

	t.Run("update with invalid follow_up_duration format rejected", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("update-id-5", "Test", models.StatusPending)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, UpdateReminderRequest{
			Message:          "Updated",
			DateTime:         time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
			FollowUpDuration: "INVALID",
			MaxFollowUps:     3,
		})

		req := httptest.NewRequest(http.MethodPut, "/api/reminders/update-id-5", body)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
		}
	})

	t.Run("update with invalid max_follow_ups rejected", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockRS.addTestReminder("update-id-6", "Test", models.StatusPending)
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		body := createRequestBody(t, UpdateReminderRequest{
			Message:      "Updated",
			DateTime:     time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
			MaxFollowUps: -10,
		})

		req := httptest.NewRequest(http.MethodPut, "/api/reminders/update-id-6", body)
		w := httptest.NewRecorder()

		handler.HandleReminder(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
		}
	})

	t.Run("response has correct JSON structure for created reminder", func(t *testing.T) {
		mockRS := NewMockReminderService()
		mockWS := NewMockWebhookService()
		handler := NewReminderHandler(mockRS, mockWS, nil)

		futureTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := createRequestBody(t, CreateReminderRequest{
			Message:          "Structure test",
			DateTime:         futureTime,
			FollowUpDuration: "P1D",
			MaxFollowUps:     3,
		})

		req := httptest.NewRequest(http.MethodPost, "/api/reminders", body)
		w := httptest.NewRecorder()

		handler.HandleReminders(w, req)

		if w.Code != http.StatusCreated {
			t.Fatalf("expected status %d, got %d: %s", http.StatusCreated, w.Code, w.Body.String())
		}

		// Verify JSON has all expected keys
		var raw map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
			t.Fatalf("failed to unmarshal response: %v", err)
		}

		expectedKeys := []string{"id", "message", "datetime", "follow_up_duration", "max_follow_ups", "follow_up_count", "status", "created_at", "updated_at"}
		for _, key := range expectedKeys {
			if _, exists := raw[key]; !exists {
				t.Errorf("expected key %q in response JSON, not found. Response: %v", key, raw)
			}
		}
	})
}

// =============================================================================
// Test: ISO 8601 Duration validation
// =============================================================================

func TestValidateISO8601Duration(t *testing.T) {
	testCases := []struct {
		duration string
		valid    bool
		desc     string
	}{
		// Valid formats
		{"P1D", true, "1 day"},
		{"P1W", true, "1 week"},
		{"P1M", true, "1 month"},
		{"P1Y", true, "1 year"},
		{"PT1H", true, "1 hour"},
		{"PT30M", true, "30 minutes"},
		{"PT1S", true, "1 second"},
		{"P1DT1H", true, "1 day and 1 hour"},
		{"P1DT1H30M", true, "1 day, 1 hour, 30 minutes"},
		{"P1DT1H30M45S", true, "complete format"},
		{"PT1.5H", true, "fractional hour"},
		{"P1.5D", true, "fractional day"},
		{"", true, "empty (defaults applied)"},

		// Invalid formats
		{"1D", false, "missing P prefix"},
		{"INVALID", false, "completely invalid"},
		{"P", false, "only P, no components"},
		{"PT", false, "T but no time components"},
		{"P1X", false, "invalid character"},
		{"P1DT1X", false, "invalid time character"},
		{"PX1D", false, "invalid format"},
		{"P1D1H", false, "missing T separator"},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			err := validateISO8601Duration(tc.duration)
			if tc.valid && err != nil {
				t.Errorf("expected valid duration %q, but got error: %v", tc.duration, err)
			}
			if !tc.valid && err == nil {
				t.Errorf("expected invalid duration %q to error, but got nil", tc.duration)
			}
		})
	}
}
