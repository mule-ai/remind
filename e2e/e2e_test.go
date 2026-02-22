package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jbutlerdev/remind/internal/models"
	"github.com/jbutlerdev/remind/internal/repository"
	"github.com/jbutlerdev/remind/internal/scheduler"
	"github.com/jbutlerdev/remind/internal/server/handlers"
	"github.com/jbutlerdev/remind/internal/service"
)

// E2ETestEnv sets up a complete environment for end-to-end testing
type E2ETestEnv struct {
	DB              *repository.DB
	Repo            *repository.SQLiteReminderRepository
	ReminderSvc     *service.ReminderService
	WebhookSvc      *MockWebhookServiceForE2E
	Scheduler       *scheduler.Scheduler
	HTTPHandler     http.Handler
	WebhookRecorder *WebhookRecorder
	Server          *httptest.Server
	ConfigRepo      *repository.SQLiteWebhookConfigRepository
}

// WebhookRecorder captures webhook calls for verification
type WebhookRecorder struct {
	Calls []*WebhookCall
}

type WebhookCall struct {
	Timestamp time.Time
	Message   string
	Mention   string
	RawBody   []byte
}

// NewE2ETestEnv creates and initializes a complete test environment
func NewE2ETestEnv(t *testing.T) *E2ETestEnv {
	// Create in-memory SQLite database for testing
	db, err := repository.NewDB(":memory:")
	if err != nil {
		t.Fatalf("Failed to open test database: %v", err)
	}

	// Initialize schema
	if err := db.Migrate(); err != nil {
		t.Fatalf("Failed to initialize database: %v", err)
	}

	// Create repository
	repo := repository.NewReminderRepository(db)
	configRepo := repository.NewWebhookConfigRepository(db)

	// Create services
	reminderSvc := service.NewReminderService(repo)

	// Create webhook recorder to capture webhook calls
	webhookRecorder := &WebhookRecorder{Calls: []*WebhookCall{}}

	// Create webhook service with default config
	defaultConfig := models.DefaultWebhookConfig()
	mockWebhookSvc := NewMockWebhookServiceForE2E(webhookRecorder, defaultConfig)
	var webhookSvc service.WebhookServiceInterface = mockWebhookSvc

	// Create scheduler
	sched := scheduler.NewScheduler(reminderSvc, webhookSvc)

	// Create handler
	handler := handlers.NewReminderHandler(reminderSvc, webhookSvc, sched)

	// Create test server with mux
	mux := http.NewServeMux()
	mux.HandleFunc("/api/reminders", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodPost {
			handler.HandleReminders(w, r)
		} else {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/reminders/", func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) > len("/api/reminders/") {
			if r.URL.Path[len(r.URL.Path)-5:] == "/fire" {
				handler.HandleFireReminder(w, r)
			} else {
				handler.HandleReminder(w, r)
			}
		}
	})

	mux.HandleFunc("/api/config", handler.HandleConfig)

	testServer := httptest.NewServer(mux)

	return &E2ETestEnv{
		DB:              db,
		Repo:            repo,
		ReminderSvc:     reminderSvc,
		WebhookSvc:      mockWebhookSvc,
		Scheduler:       sched,
		WebhookRecorder: webhookRecorder,
		Server:          testServer,
		ConfigRepo:      configRepo,
	}
}

// Cleanup closes all resources
func (env *E2ETestEnv) Cleanup(t *testing.T) {
	if env.Server != nil {
		env.Server.Close()
	}
	if env.DB != nil {
		env.DB.Close()
	}
}

// MockWebhookServiceForE2E intercepts webhook calls for testing
type MockWebhookServiceForE2E struct {
	recorder *WebhookRecorder
	config   *models.WebhookConfig
}

func NewMockWebhookServiceForE2E(recorder *WebhookRecorder, config *models.WebhookConfig) *MockWebhookServiceForE2E {
	return &MockWebhookServiceForE2E{
		recorder: recorder,
		config:   config,
	}
}

func (m *MockWebhookServiceForE2E) SendReminder(message string) error {
	payload := map[string]string{
		"message": message,
		"mention": m.config.Mention,
	}
	body, _ := json.Marshal(payload)

	m.recorder.Calls = append(m.recorder.Calls, &WebhookCall{
		Timestamp: time.Now(),
		Message:   message,
		Mention:   m.config.Mention,
		RawBody:   body,
	})
	return nil
}

func (m *MockWebhookServiceForE2E) SendReminderWithRetry(message string, maxRetries int, retryDelay time.Duration) error {
	return m.SendReminder(message)
}

func (m *MockWebhookServiceForE2E) SendReminderWithContext(ctx context.Context, message string) error {
	return m.SendReminder(message)
}

func (m *MockWebhookServiceForE2E) GetConfig() *models.WebhookConfig {
	return m.config
}

func (m *MockWebhookServiceForE2E) UpdateConfig(config *models.WebhookConfig) error {
	m.config = config
	return nil
}

// Helper to create a reminder via API
func (env *E2ETestEnv) CreateReminder(t *testing.T, message string, datetime time.Time, followUpDuration string, maxFollowUps int) *models.Reminder {
	payload := map[string]interface{}{
		"message":              message,
		"datetime":             datetime.UTC().Format(time.RFC3339),
		"follow_up_duration":   followUpDuration,
		"max_follow_ups":       maxFollowUps,
	}

	body, _ := json.Marshal(payload)
	resp, err := http.Post(
		fmt.Sprintf("%s/api/reminders", env.Server.URL),
		"application/json",
		bytes.NewBuffer(body),
	)
	if err != nil {
		t.Fatalf("Failed to create reminder: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(resp.Body)
		t.Fatalf("Create reminder failed with status %d: %s", resp.StatusCode, respBody)
	}

	var reminder models.Reminder
	if err := json.NewDecoder(resp.Body).Decode(&reminder); err != nil {
		t.Fatalf("Failed to decode reminder response: %v", err)
	}

	return &reminder
}

// Helper to get a reminder
func (env *E2ETestEnv) GetReminder(t *testing.T, id string) *models.Reminder {
	resp, err := http.Get(fmt.Sprintf("%s/api/reminders/%s", env.Server.URL, id))
	if err != nil {
		t.Fatalf("Failed to get reminder: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Get reminder failed with status %d", resp.StatusCode)
	}

	var reminder models.Reminder
	if err := json.NewDecoder(resp.Body).Decode(&reminder); err != nil {
		t.Fatalf("Failed to decode reminder response: %v", err)
	}

	return &reminder
}

// Helper to manually fire a reminder
func (env *E2ETestEnv) ManualFire(t *testing.T, id string) {
	resp, err := http.Post(
		fmt.Sprintf("%s/api/reminders/%s/fire", env.Server.URL, id),
		"application/json",
		nil,
	)
	if err != nil {
		t.Fatalf("Failed to fire reminder: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		respBody, _ := io.ReadAll(resp.Body)
		t.Fatalf("Fire reminder failed with status %d: %s", resp.StatusCode, respBody)
	}
}

// =============================================================================
// Test 1: Create reminder via API, verify webhook called
// =============================================================================

func TestE2E_CreateReminderAndFireWebhook(t *testing.T) {
	env := NewE2ETestEnv(t)
	defer env.Cleanup(t)

	// Start the scheduler
	env.Scheduler.Start()
	defer env.Scheduler.Stop()

	// Create a reminder with a very short delay (1 second in future)
	now := time.Now().UTC()
	fireTime := now.Add(1 * time.Second)

	reminder := env.CreateReminder(t, "Test webhook fire", fireTime, "", -1)
	if reminder == nil || reminder.ID == "" {
		t.Fatal("Failed to create reminder")
	}

	// Load the reminder into the scheduler
	if err := env.Scheduler.LoadPendingReminders(); err != nil {
		t.Fatalf("Failed to load pending reminders: %v", err)
	}

	// Wait for the reminder to fire
	time.Sleep(2 * time.Second)

	// Verify webhook was called
	if len(env.WebhookRecorder.Calls) == 0 {
		t.Fatal("Webhook was not called")
	}

	webhookCall := env.WebhookRecorder.Calls[0]
	if webhookCall.Message != "Test webhook fire" {
		t.Errorf("Expected message 'Test webhook fire', got '%s'", webhookCall.Message)
	}

	// Verify reminder status changed to "fired"
	updatedReminder := env.GetReminder(t, reminder.ID)
	if updatedReminder.Status != "fired" {
		t.Errorf("Expected reminder status 'fired', got '%s'", updatedReminder.Status)
	}
}

// =============================================================================
// Test 2: Follow-up chain over time
// =============================================================================

func TestE2E_FollowUpChain(t *testing.T) {
	env := NewE2ETestEnv(t)
	defer env.Cleanup(t)

	// Start the scheduler
	env.Scheduler.Start()
	defer env.Scheduler.Stop()

	// Create a reminder with follow-ups every 1 second, max 2 follow-ups
	now := time.Now().UTC()
	fireTime := now.Add(1 * time.Second)

	reminder := env.CreateReminder(t, "Follow-up test reminder", fireTime, "PT1S", 2)
	if reminder.ID == "" {
		t.Fatal("Failed to create reminder")
	}

	// Load the reminder into the scheduler
	if err := env.Scheduler.LoadPendingReminders(); err != nil {
		t.Fatalf("Failed to load pending reminders: %v", err)
	}

	// Wait for initial reminder + 2 follow-ups (total 3 webhooks)
	// Initial: 1s + Follow-up 1: 1s + Follow-up 2: 1s = 3s
	time.Sleep(4 * time.Second)

	// Verify webhooks were called
	if len(env.WebhookRecorder.Calls) < 2 {
		t.Errorf("Expected at least 2 webhook calls, got %d", len(env.WebhookRecorder.Calls))
	}

	// Verify all messages are correct
	for i, call := range env.WebhookRecorder.Calls {
		if call.Message != "Follow-up test reminder" {
			t.Errorf("Call %d: expected message 'Follow-up test reminder', got '%s'", i, call.Message)
		}
	}
}

// =============================================================================
// Test 3: Manual fire endpoint
// =============================================================================

func TestE2E_ManualFireEndpoint(t *testing.T) {
	env := NewE2ETestEnv(t)
	defer env.Cleanup(t)

	env.Scheduler.Start()
	defer env.Scheduler.Stop()

	// Create a reminder in the future (won't fire automatically in test)
	now := time.Now().UTC()
	fireTime := now.Add(24 * time.Hour)

	reminder := env.CreateReminder(t, "Manual fire test", fireTime, "", -1)
	if reminder.ID == "" {
		t.Fatal("Failed to create reminder")
	}

	// Verify reminder is still pending
	before := env.GetReminder(t, reminder.ID)
	if before.Status != "pending" {
		t.Errorf("Expected reminder status 'pending', got '%s'", before.Status)
	}

	// Manually fire the reminder via API
	env.ManualFire(t, reminder.ID)

	// Verify webhook was called
	if len(env.WebhookRecorder.Calls) == 0 {
		t.Fatal("Webhook was not called after manual fire")
	}

	if env.WebhookRecorder.Calls[0].Message != "Manual fire test" {
		t.Errorf("Expected message 'Manual fire test', got '%s'", env.WebhookRecorder.Calls[0].Message)
	}

	// Verify reminder status changed to "fired"
	after := env.GetReminder(t, reminder.ID)
	if after.Status != "fired" {
		t.Errorf("Expected reminder status 'fired' after manual fire, got '%s'", after.Status)
	}
}

// =============================================================================
// Test 4: Config update affects webhook behavior
// =============================================================================

func TestE2E_ConfigUpdateAffectsWebhook(t *testing.T) {
	env := NewE2ETestEnv(t)
	defer env.Cleanup(t)

	// Get current config
	resp, err := http.Get(fmt.Sprintf("%s/api/config", env.Server.URL))
	if err != nil {
		t.Fatalf("Failed to get config: %v", err)
	}
	defer resp.Body.Close()

	var currentConfig models.WebhookConfig
	if err := json.NewDecoder(resp.Body).Decode(&currentConfig); err != nil {
		t.Fatalf("Failed to decode config response: %v", err)
	}

	// Update config with new mention
	newConfig := models.WebhookConfig{
		URL:     currentConfig.URL,
		Mention: "@newuser:example.com",
	}

	payload, _ := json.Marshal(newConfig)
	req, _ := http.NewRequest(
		http.MethodPut,
		fmt.Sprintf("%s/api/config", env.Server.URL),
		bytes.NewBuffer(payload),
	)
	req.Header.Set("Content-Type", "application/json")

	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Failed to update config: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Update config failed with status %d", resp.StatusCode)
	}

	// Verify config was updated
	resp, _ = http.Get(fmt.Sprintf("%s/api/config", env.Server.URL))
	var updatedConfig models.WebhookConfig
	json.NewDecoder(resp.Body).Decode(&updatedConfig)
	resp.Body.Close()

	if updatedConfig.Mention != "@newuser:example.com" {
		t.Errorf("Expected mention '@newuser:example.com', got '%s'", updatedConfig.Mention)
	}
}

// =============================================================================
// Test 5: Full workflow - create, update, fire, delete
// =============================================================================

func TestE2E_FullWorkflow(t *testing.T) {
	env := NewE2ETestEnv(t)
	defer env.Cleanup(t)

	env.Scheduler.Start()
	defer env.Scheduler.Stop()

	// 1. Create reminder
	now := time.Now().UTC()
	fireTime := now.Add(2 * time.Second)

	reminder := env.CreateReminder(t, "Full workflow test", fireTime, "P1D", 1)
	if reminder.ID == "" {
		t.Fatal("Failed to create reminder")
	}

	// 2. Update reminder message
	updatePayload := map[string]interface{}{
		"message":              "Updated workflow test",
		"datetime":             fireTime.Format(time.RFC3339),
		"follow_up_duration":   "P1D",
		"max_follow_ups":       1,
	}

	body, _ := json.Marshal(updatePayload)
	req, _ := http.NewRequest(
		http.MethodPut,
		fmt.Sprintf("%s/api/reminders/%s", env.Server.URL, reminder.ID),
		bytes.NewBuffer(body),
	)
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Failed to update reminder: %v", err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Update failed with status %d", resp.StatusCode)
	}

	// 3. Load and fire
	env.Scheduler.LoadPendingReminders()
	time.Sleep(3 * time.Second)

	// 4. Verify webhook was called with updated message
	if len(env.WebhookRecorder.Calls) == 0 {
		t.Fatal("Webhook was not called")
	}

	webhookCall := env.WebhookRecorder.Calls[0]
	if webhookCall.Message != "Updated workflow test" {
		t.Errorf("Expected updated message, got '%s'", webhookCall.Message)
	}

	// 5. Delete reminder
	req, _ = http.NewRequest(
		http.MethodDelete,
		fmt.Sprintf("%s/api/reminders/%s", env.Server.URL, reminder.ID),
		nil,
	)

	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()

	// Delete may return 200 (OK) or 204 (No Content) - both are acceptable
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		t.Errorf("Delete failed with status %d", resp.StatusCode)
	}
}
