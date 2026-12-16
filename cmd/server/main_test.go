package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LectureLog/lecturelog-web/internal/coreclient"
	"github.com/LectureLog/lecturelog-web/internal/lecture"
)

func TestCoreTasksAdapter_RetryTask(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    any
		wantID  string
		wantErr error
		anyErr  bool
	}{
		{
			name:   "200_same_id",
			status: http.StatusOK,
			body:   coreclient.CreateTaskResponse{TaskId: "task-1"},
			wantID: "task-1",
		},
		{
			name:   "200_different_id",
			status: http.StatusOK,
			body:   coreclient.CreateTaskResponse{TaskId: "task-other"},
			anyErr: true,
		},
		{
			name:    "404_fallback",
			status:  http.StatusNotFound,
			body:    coreclient.ErrorResponse{Detail: "not found"},
			wantErr: lecture.ErrRetryTaskFallback,
		},
		{
			name:    "410_fallback",
			status:  http.StatusGone,
			body:    coreclient.ErrorResponse{Detail: "gone"},
			wantErr: lecture.ErrRetryTaskFallback,
		},
		{
			name:    "409_conflict",
			status:  http.StatusConflict,
			body:    coreclient.ErrorResponse{Detail: "already running"},
			wantErr: lecture.ErrNotFailed,
		},
		{
			name:   "503_no_fallback",
			status: http.StatusServiceUnavailable,
			body:   coreclient.ErrorResponse{Detail: "unavailable"},
			anyErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/tasks/task-1/retry" {
					t.Errorf("неожиданный запрос: %s %s", r.Method, r.URL.Path)
					http.Error(w, "bad", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(tc.body)
			}))
			defer srv.Close()

			cc, err := coreclient.New(coreclient.Config{BaseURL: srv.URL})
			if err != nil {
				t.Fatalf("coreclient.New: %v", err)
			}
			adapter := &coreTasksAdapter{core: cc}

			gotID, err := adapter.RetryTask(context.Background(), "task-1")
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, ожидали %v", err, tc.wantErr)
				}
				return
			}
			if tc.anyErr {
				if err == nil {
					t.Fatalf("ожидалась ошибка, получили id=%q", gotID)
				}
				if errors.Is(err, lecture.ErrRetryTaskFallback) || errors.Is(err, lecture.ErrNotFailed) {
					t.Fatalf("ошибка не должна маппиться в fallback/not-failed: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("неожиданная ошибка: %v", err)
			}
			if gotID != tc.wantID {
				t.Fatalf("id = %q, ожидали %q", gotID, tc.wantID)
			}
		})
	}
}

type stubRetryRepo struct {
	lec        lecture.Lecture
	savedTasks []string
}

func (r *stubRetryRepo) ListByOwner(context.Context, string) ([]lecture.Lecture, error) {
	return nil, nil
}
func (r *stubRetryRepo) FindByID(context.Context, string) (*lecture.Lecture, error) {
	cp := r.lec
	return &cp, nil
}
func (r *stubRetryRepo) Rename(context.Context, string, string, string) (int64, error) { return 0, nil }
func (r *stubRetryRepo) SetVisibility(context.Context, string, string, string) (int64, error) {
	return 0, nil
}
func (r *stubRetryRepo) Delete(context.Context, string, string) (int64, error) { return 0, nil }
func (r *stubRetryRepo) SetCoreTaskProcessing(_ context.Context, _, _, coreTaskID string) (int64, error) {
	r.savedTasks = append(r.savedTasks, coreTaskID)
	r.lec.CoreTaskID = coreTaskID
	r.lec.Status = lecture.StatusProcessing
	return 1, nil
}

func TestLectureRetry_WithCoreTasksAdapter(t *testing.T) {
	cases := []struct {
		name         string
		retryStatus  int
		wantCreate   int
		wantSavedID  string
		wantErr      bool
		wantNotFail  bool
	}{
		{name: "200_inplace", retryStatus: http.StatusOK, wantCreate: 0, wantSavedID: "task-keep"},
		{name: "404_fallback", retryStatus: http.StatusNotFound, wantCreate: 1, wantSavedID: "task-new"},
		{name: "410_fallback", retryStatus: http.StatusGone, wantCreate: 1, wantSavedID: "task-new"},
		{name: "409_conflict_no_create", retryStatus: http.StatusConflict, wantCreate: 0, wantErr: true, wantNotFail: true},
		{name: "500_error_no_create", retryStatus: http.StatusInternalServerError, wantCreate: 0, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			createHits := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/tasks/task-keep/retry":
					w.WriteHeader(tc.retryStatus)
					if tc.retryStatus == http.StatusOK {
						_ = json.NewEncoder(w).Encode(coreclient.CreateTaskResponse{TaskId: "task-keep"})
					} else {
						_ = json.NewEncoder(w).Encode(coreclient.ErrorResponse{Detail: "err"})
					}
				case "/api/v1/tasks":
					createHits++
					w.WriteHeader(http.StatusOK)
					_ = json.NewEncoder(w).Encode(coreclient.CreateTaskResponse{TaskId: "task-new"})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			cc, err := coreclient.New(coreclient.Config{BaseURL: srv.URL})
			if err != nil {
				t.Fatalf("coreclient.New: %v", err)
			}
			repo := &stubRetryRepo{
				lec: lecture.Lecture{
					ID:         "lec-1",
					OwnerID:    "owner-1",
					CoreTaskID: "task-keep",
					Status:     lecture.StatusFailed,
					S3Key:      "uploads/u/a.mp3",
					SourceKind: "audio",
				},
			}
			svc := lecture.NewService(repo, &coreTasksAdapter{core: cc})

			got, err := svc.Retry(context.Background(), "lec-1", "owner-1")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ожидалась ошибка, получили %+v", got)
				}
				if tc.wantNotFail && !errors.Is(err, lecture.ErrNotFailed) {
					t.Fatalf("ошибка = %v, ожидали ErrNotFailed", err)
				}
				if len(repo.savedTasks) != 0 {
					t.Fatalf("БД не должна обновляться при ошибке: %v", repo.savedTasks)
				}
			} else {
				if err != nil {
					t.Fatalf("неожиданная ошибка: %v", err)
				}
				if got.CoreTaskID != tc.wantSavedID || got.Status != lecture.StatusProcessing {
					t.Fatalf("результат = %+v, ожидали task=%q status=processing", got, tc.wantSavedID)
				}
			}
			if createHits != tc.wantCreate {
				t.Fatalf("POST /api/v1/tasks вызовов = %d, ожидали %d", createHits, tc.wantCreate)
			}
		})
	}
}
