package service

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jbutlerdev/remind/internal/models"
	"github.com/jbutlerdev/remind/internal/repository"
)

// Default follow-up values from spec
const (
	DefaultFollowUpDuration = "P1D"
	DefaultMaxFollowUps     = -1
)

// ReminderService handles reminder business logic
type ReminderService struct {
	repo repository.ReminderRepository
}
func NewReminderService(repo repository.ReminderRepository) *ReminderService {
	return &ReminderService{
		repo: repo,
	}
}

// CreateReminder creates a new reminder with validation and default values
// If followUpDuration is empty, defaults to P1D (daily)
// If maxFollowUps is 0, defaults to -1 (infinite)
func (s *ReminderService) CreateReminder(message string, datetime time.Time, followUpDuration string, maxFollowUps int) (*models.Reminder, error) {
	// Validate inputs and apply defaults
	validatedMsg, validatedDatetime, validatedFollowUp, validatedMax, err := s.validateAndApplyDefaults(message, datetime, followUpDuration, maxFollowUps)
	if err != nil {
		return nil, err
	}

	// Create the reminder
	now := time.Now()
	reminder := &models.Reminder{
		ID:               uuid.New().String(),
		Message:          validatedMsg,
		DateTime:         validatedDatetime,
		FollowUpDuration: validatedFollowUp,
		MaxFollowUps:     validatedMax,
		FollowUpCount:    0,
		CreatedAt:        now,
		UpdatedAt:        now,
		Status:           models.StatusPending,
	}

	// Validate the reminder
	if err := reminder.Validate(); err != nil {
		return nil, err
	}

	// Save to repository
	if err := s.repo.Create(reminder); err != nil {
		return nil, fmt.Errorf("failed to create reminder: %w", err)
	}

	return reminder, nil
}

// GetReminder retrieves a reminder by ID
func (s *ReminderService) GetReminder(id string) (*models.Reminder, error) {
	return s.repo.GetByID(id)
}

// ListReminders lists all reminders
func (s *ReminderService) ListReminders() ([]*models.Reminder, error) {
	return s.repo.ListAll()
}

// ListRemindersWithFilters lists reminders matching the provided filters
func (s *ReminderService) ListRemindersWithFilters(filters *repository.ReminderFilters) ([]*models.Reminder, error) {
	return s.repo.ListWithFilters(filters)
}

// ListPendingReminders lists all pending reminders
func (s *ReminderService) ListPendingReminders() ([]*models.Reminder, error) {
	return s.repo.ListPending()
}

// UpdateReminder updates an existing reminder
func (s *ReminderService) UpdateReminder(id string, message string, datetime time.Time, followUpDuration string, maxFollowUps int) (*models.Reminder, error) {
	// Get existing reminder
	existing, err := s.repo.GetByID(id)
	if err != nil {
		return nil, fmt.Errorf("failed to get reminder: %w", err)
	}
	if existing == nil {
		return nil, errors.New("reminder not found")
	}

	// Validate inputs and apply defaults
	validatedMsg, validatedDatetime, validatedFollowUp, validatedMax, err := s.validateAndApplyDefaults(message, datetime, followUpDuration, maxFollowUps)
	if err != nil {
		return nil, err
	}

	// Update fields
	existing.Message = validatedMsg
	existing.DateTime = validatedDatetime
	existing.FollowUpDuration = validatedFollowUp
	existing.MaxFollowUps = validatedMax
	existing.UpdatedAt = time.Now()

	// Validate the updated reminder
	if err := existing.Validate(); err != nil {
		return nil, err
	}

	// Update in repository
	if err := s.repo.Update(existing); err != nil {
		return nil, fmt.Errorf("failed to update reminder: %w", err)
	}

	return existing, nil
}

// DeleteReminder deletes a reminder by ID
func (s *ReminderService) DeleteReminder(id string) error {
	// Check if reminder exists
	existing, err := s.repo.GetByID(id)
	if err != nil {
		return fmt.Errorf("failed to get reminder: %w", err)
	}
	if existing == nil {
		return errors.New("reminder not found")
	}

	return s.repo.Delete(id)
}

// UpdateReminderStatus updates the status of a reminder
func (s *ReminderService) UpdateReminderStatus(id string, status string) error {
	// Validate status
	if status != models.StatusPending && status != models.StatusFired && status != models.StatusCancelled {
		return fmt.Errorf("invalid status: %s", status)
	}

	return s.repo.UpdateStatus(id, status)
}

// UpdateFollowUpCount updates only the follow-up count of a reminder
func (s *ReminderService) UpdateFollowUpCount(id string, count int) error {
	if count < 0 {
		return fmt.Errorf("follow-up count cannot be negative")
	}
	return s.repo.UpdateFollowUpCount(id, count)
}

// GetNextFollowUpTime calculates the next follow-up time based on ISO 8601 duration
func (s *ReminderService) GetNextFollowUpTime(duration string, from time.Time) (time.Time, error) {
	d, err := parseISODuration(duration)
	if err != nil {
		return time.Time{}, err
	}
	return from.Add(d), nil
}

// ShouldContinueFollowUp checks if follow-up should continue based on current count and max
func (s *ReminderService) ShouldContinueFollowUp(currentCount int, maxCount int) bool {
	// If max is -1, continue forever (infinite)
	if maxCount == -1 {
		return true
	}
	// Continue if we haven't reached the max
	return currentCount < maxCount
}

// ParseDuration parses an ISO 8601 duration string and returns time.Duration
func (s *ReminderService) ParseDuration(isoDuration string) (time.Duration, error) {
	return parseISODuration(isoDuration)
}

// validateAndApplyDefaults validates inputs and applies default values
// Default follow-up values from spec:
// - Only apply defaults when user wants follow-ups (provides follow_up_duration OR max_follow_ups > 0)
// - If neither is provided, leave both empty/0 (no follow-ups)
func (s *ReminderService) validateAndApplyDefaults(message string, datetime time.Time, followUpDuration string, maxFollowUps int) (string, time.Time, string, int, error) {
	// Validate message is not empty
	if message == "" {
		return "", time.Time{}, "", 0, errors.New("message cannot be empty")
	}

	// Validate datetime is in the future
	if !datetime.IsZero() && datetime.Before(time.Now()) {
		return "", time.Time{}, "", 0, errors.New("datetime cannot be in the past")
	}

	// Determine if user wants follow-ups
	// User wants follow-ups if they provide follow_up_duration OR max_follow_ups != 0
	// Note: max_follow_ups = -1 means infinite, which still indicates user wants follow-ups
	wantsFollowUps := followUpDuration != "" || maxFollowUps != 0

	// Apply defaults only if user wants follow-ups
	if wantsFollowUps {
		// Apply default duration if not provided
		if followUpDuration == "" {
			followUpDuration = DefaultFollowUpDuration
		}
		// Apply default max follow-ups if not provided (maxFollowUps == 0 means not provided)
		if maxFollowUps == 0 {
			maxFollowUps = DefaultMaxFollowUps
		}
	}
	// If user doesn't want follow-ups, leave both empty/0

	return message, datetime, followUpDuration, maxFollowUps, nil
}

// parseISODuration parses an ISO 8601 duration string (e.g., P1D, PT1H, P1W)
// and returns time.Duration
func parseISODuration(d string) (time.Duration, error) {
	if d == "" {
		return 0, errors.New("duration cannot be empty")
	}

	// Simple parser for common ISO 8601 duration formats
	// Formats: PnY, PnW, PnD, PTnH, PTnM, PTnS, PnDTnH, etc.
	if len(d) < 2 || d[0] != 'P' {
		return 0, errors.New("invalid ISO 8601 duration format: must start with 'P' (e.g., P1D for 1 day, PT1H for 1 hour)")
	}

	// Check if it has time component
	hasTime := false
	datePart := d
	if idx := indexOf(d, 'T'); idx != -1 {
		datePart = d[1:idx]
		hasTime = true
	} else {
		datePart = d[1:]
	}

	var totalDuration time.Duration

	// Parse date part (Y, W, D)
	if hasTime {
		// Date part is between P and T
		for i := 0; i < len(datePart); i++ {
			j := i
			for j < len(datePart) && (datePart[j] >= '0' && datePart[j] <= '9') {
				j++
			}
			if i == j {
				return 0, errors.New("invalid duration format: missing number before unit")
			}
			var num int
			fmt.Sscanf(datePart[i:j], "%d", &num)
			unit := datePart[j]

			switch unit {
			case 'Y':
				totalDuration += time.Duration(num) * 365 * 24 * time.Hour
			case 'W':
				totalDuration += time.Duration(num) * 7 * 24 * time.Hour
			case 'D':
				totalDuration += time.Duration(num) * 24 * time.Hour
			default:
				return 0, fmt.Errorf("invalid date unit: %c (use D for days, W for weeks, Y for years)", unit)
			}
			i = j
		}

		// Parse time part (after T)
		timePart := d[indexOf(d, 'T')+1:]
		for i := 0; i < len(timePart); i++ {
			j := i
			for j < len(timePart) && (timePart[j] >= '0' && timePart[j] <= '9') {
				j++
			}
			if i == j {
				return 0, errors.New("invalid duration format: missing number before time unit")
			}
			var num int
			fmt.Sscanf(timePart[i:j], "%d", &num)
			unit := timePart[j]

			switch unit {
			case 'H':
				totalDuration += time.Duration(num) * time.Hour
			case 'M':
				totalDuration += time.Duration(num) * time.Minute
			case 'S':
				totalDuration += time.Duration(num) * time.Second
			default:
				return 0, fmt.Errorf("invalid time unit: %c (use H for hours, M for minutes, S for seconds)", unit)
			}
			i = j
		}
	} else {
		// No time component, parse all as date
		for i := 0; i < len(datePart); i++ {
			j := i
			for j < len(datePart) && (datePart[j] >= '0' && datePart[j] <= '9') {
				j++
			}
			if i == j {
				return 0, errors.New("invalid duration format: missing number before unit")
			}
			var num int
			fmt.Sscanf(datePart[i:j], "%d", &num)
			unit := datePart[j]

			switch unit {
			case 'Y':
				totalDuration += time.Duration(num) * 365 * 24 * time.Hour
			case 'W':
				totalDuration += time.Duration(num) * 7 * 24 * time.Hour
			case 'D':
				totalDuration += time.Duration(num) * 24 * time.Hour
			case 'M':
				// Could be months - convert to approx 30 days
				totalDuration += time.Duration(num) * 30 * 24 * time.Hour
			default:
				return 0, fmt.Errorf("invalid unit: %c (use D for days, W for weeks, Y for years, M for months)", unit)
			}
			i = j
		}
	}

	return totalDuration, nil
}

// indexOf returns the index of the first occurrence of the rune in the string,
// or -1 if not found
func indexOf(s string, r rune) int {
	for i, c := range s {
		if c == r {
			return i
		}
	}
	return -1
}

// Package-level helper functions for use by mocks and external callers

// GetNextFollowUpTime calculates the next follow-up time based on ISO 8601 duration
// This is a package-level function wrapper for convenience
func GetNextFollowUpTime(duration string, from time.Time) (time.Time, error) {
	d, err := parseISODuration(duration)
	if err != nil {
		return time.Time{}, err
	}
	return from.Add(d), nil
}

// ShouldContinueFollowUp checks if follow-up should continue based on current count and max
// This is a package-level function wrapper for convenience
func ShouldContinueFollowUp(currentCount int, maxCount int) bool {
	// If max is -1, continue forever (infinite)
	if maxCount == -1 {
		return true
	}
	// Continue if we haven't reached the max
	return currentCount < maxCount
}

// ParseDuration parses an ISO 8601 duration string and returns time.Duration
// This is a package-level function wrapper for convenience
func ParseDuration(isoDuration string) (time.Duration, error) {
	return parseISODuration(isoDuration)
}