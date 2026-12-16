package lecture_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LectureLog/lecturelog-web/internal/lecture"
)

// ─── Моки ────────────────────────────────────────────────────────────────────

// mockRepo — мок-реализация lecture.Repository для юнит-тестов (без Postgres).
type mockRepo struct {
	listByOwner           func(ctx context.Context, ownerID string) ([]lecture.Lecture, error)
	findByID              func(ctx context.Context, lectureID string) (*lecture.Lecture, error)
	rename                func(ctx context.Context, lectureID, ownerID, title string) (int64, error)
	setVisibility         func(ctx context.Context, lectureID, ownerID, visibility string) (int64, error)
	delete_               func(ctx context.Context, lectureID, ownerID string) (int64, error)
	setCoreTaskProcessing func(ctx context.Context, lectureID, ownerID, coreTaskID string) (int64, error)
	// журнал вызовов для проверки порядка
	mu    sync.Mutex
	calls []string
}

func (m *mockRepo) record(name string) {
	m.mu.Lock()
	m.calls = append(m.calls, name)
	m.mu.Unlock()
}

func (m *mockRepo) ListByOwner(ctx context.Context, ownerID string) ([]lecture.Lecture, error) {
	m.record("ListByOwner")
	if m.listByOwner != nil {
		return m.listByOwner(ctx, ownerID)
	}
	return nil, nil
}

func (m *mockRepo) FindByID(ctx context.Context, lectureID string) (*lecture.Lecture, error) {
	m.record("FindByID")
	if m.findByID != nil {
		return m.findByID(ctx, lectureID)
	}
	return nil, nil
}

func (m *mockRepo) Rename(ctx context.Context, lectureID, ownerID, title string) (int64, error) {
	m.record("Rename")
	if m.rename != nil {
		return m.rename(ctx, lectureID, ownerID, title)
	}
	return 1, nil
}

func (m *mockRepo) SetVisibility(ctx context.Context, lectureID, ownerID, visibility string) (int64, error) {
	m.record("SetVisibility")
	if m.setVisibility != nil {
		return m.setVisibility(ctx, lectureID, ownerID, visibility)
	}
	return 1, nil
}

func (m *mockRepo) Delete(ctx context.Context, lectureID, ownerID string) (int64, error) {
	m.record("Delete")
	if m.delete_ != nil {
		return m.delete_(ctx, lectureID, ownerID)
	}
	return 1, nil
}

func (m *mockRepo) SetCoreTaskProcessing(ctx context.Context, lectureID, ownerID, coreTaskID string) (int64, error) {
	m.record("SetCoreTaskProcessing")
	if m.setCoreTaskProcessing != nil {
		return m.setCoreTaskProcessing(ctx, lectureID, ownerID, coreTaskID)
	}
	return 1, nil
}

// mockCore — мок-реализация lecture.CoreTasks для юнит-тестов.
type mockCore struct {
	deleteTask func(ctx context.Context, coreTaskID string) error
	retryTask  func(ctx context.Context, coreTaskID string) (string, error)
	createTask func(ctx context.Context, p lecture.CreateTaskParams) (string, error)
	mu         sync.Mutex
	calls      []string
}

func (m *mockCore) record(name string) {
	m.mu.Lock()
	m.calls = append(m.calls, name)
	m.mu.Unlock()
}

func (m *mockCore) DeleteTask(ctx context.Context, coreTaskID string) error {
	m.record("DeleteTask")
	if m.deleteTask != nil {
		return m.deleteTask(ctx, coreTaskID)
	}
	return nil
}

func (m *mockCore) RetryTask(ctx context.Context, coreTaskID string) (string, error) {
	m.record("RetryTask")
	if m.retryTask != nil {
		return m.retryTask(ctx, coreTaskID)
	}
	return coreTaskID, nil
}

func (m *mockCore) CreateTask(ctx context.Context, p lecture.CreateTaskParams) (string, error) {
	m.record("CreateTask")
	if m.createTask != nil {
		return m.createTask(ctx, p)
	}
	return "new-task-id", nil
}

// ─── Тесты List ──────────────────────────────────────────────────────────────

// TestService_List_OK проверяет, что List возвращает лекции владельца.
func TestService_List_OK(t *testing.T) {
	now := time.Now()
	repo := &mockRepo{
		listByOwner: func(_ context.Context, ownerID string) ([]lecture.Lecture, error) {
			if ownerID != "user-1" {
				t.Errorf("ListByOwner ownerID = %q, ожидается %q", ownerID, "user-1")
			}
			return []lecture.Lecture{
				{ID: "lec-1", OwnerID: "user-1", Title: "Алгебра", Status: lecture.StatusReady, UpdatedAt: now},
				{ID: "lec-2", OwnerID: "user-1", Title: "Физика", Status: lecture.StatusProcessing, UpdatedAt: now},
			}, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	lectures, err := svc.List(context.Background(), "user-1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(lectures) != 2 {
		t.Fatalf("List: len = %d, ожидается 2", len(lectures))
	}
	if lectures[0].ID != "lec-1" {
		t.Errorf("lectures[0].ID = %q, ожидается %q", lectures[0].ID, "lec-1")
	}
}

// ─── Тесты Rename ─────────────────────────────────────────────────────────────

// TestService_Rename_EmptyTitle проверяет, что пустой заголовок — ошибка валидации.
func TestService_Rename_EmptyTitle(t *testing.T) {
	svc := lecture.NewService(&mockRepo{}, &mockCore{})
	_, err := svc.Rename(context.Background(), "lec-1", "user-1", "   ")
	if err == nil {
		t.Fatal("Rename с пустым title: ожидается ошибка")
	}
}

// TestService_Rename_TitleTooLong проверяет лимит длины заголовка (~200 символов).
func TestService_Rename_TitleTooLong(t *testing.T) {
	longTitle := ""
	for i := 0; i < 201; i++ {
		longTitle += "а"
	}
	svc := lecture.NewService(&mockRepo{}, &mockCore{})
	_, err := svc.Rename(context.Background(), "lec-1", "user-1", longTitle)
	if err == nil {
		t.Fatal("Rename с длинным title: ожидается ошибка")
	}
}

// TestService_Rename_NotOwner проверяет, что чужая лекция → ErrNotFound.
func TestService_Rename_NotOwner(t *testing.T) {
	repo := &mockRepo{
		rename: func(_ context.Context, _, _, _ string) (int64, error) {
			return 0, nil // affected=0 → не его
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	_, err := svc.Rename(context.Background(), "lec-1", "user-1", "Новое название")
	if err == nil {
		t.Fatal("Rename чужой лекции: ожидается ошибка")
	}
}

// ─── Тесты SetVisibility ─────────────────────────────────────────────────────

// TestService_SetVisibility_PublicOnReady проверяет публикацию готовой лекции.
func TestService_SetVisibility_PublicOnReady(t *testing.T) {
	readyLecture := &lecture.Lecture{
		ID: "lec-1", OwnerID: "user-1",
		Status:     lecture.StatusReady,
		Visibility: lecture.VisibilityPrivate,
	}
	repo := &mockRepo{
		setVisibility: func(_ context.Context, _, _, _ string) (int64, error) {
			return 1, nil // affected=1 → успех
		},
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			updated := *readyLecture
			updated.Visibility = lecture.VisibilityPublic
			return &updated, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	lec, err := svc.SetVisibility(context.Background(), "lec-1", "user-1", lecture.VisibilityPublic)
	if err != nil {
		t.Fatalf("SetVisibility public на ready: %v", err)
	}
	if lec.Visibility != lecture.VisibilityPublic {
		t.Errorf("Visibility = %q, ожидается %q", lec.Visibility, lecture.VisibilityPublic)
	}
}

// TestService_SetVisibility_PublicOnProcessing проверяет, что public на не-ready → ErrNotReady.
func TestService_SetVisibility_PublicOnProcessing(t *testing.T) {
	processingLecture := &lecture.Lecture{
		ID: "lec-1", OwnerID: "user-1",
		Status:     lecture.StatusProcessing,
		Visibility: lecture.VisibilityPrivate,
	}
	repo := &mockRepo{
		setVisibility: func(_ context.Context, _, _, _ string) (int64, error) {
			return 0, nil // affected=0 → статус не ready
		},
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return processingLecture, nil // лекция существует, но не ready
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	_, err := svc.SetVisibility(context.Background(), "lec-1", "user-1", lecture.VisibilityPublic)
	if err == nil {
		t.Fatal("SetVisibility public на processing: ожидается ошибка")
	}
	// Ошибка должна быть ErrNotReady, не ErrNotFound
	if err != lecture.ErrNotReady {
		t.Errorf("ошибка = %v, ожидается ErrNotReady", err)
	}
}

// TestService_SetVisibility_PublicNotOwner проверяет, что попытка опубликовать
// ЧУЖУЮ не-ready лекцию не раскрывает её существование/статус: должна вернуться
// ErrNotFound (404), а не ErrNotReady (409). Иначе посторонний по перебору ID
// мог бы отличить «чужая не-ready лекция существует» от «не существует».
func TestService_SetVisibility_PublicNotOwner(t *testing.T) {
	foreignLecture := &lecture.Lecture{
		ID: "lec-1", OwnerID: "other-user",
		Status:     lecture.StatusProcessing,
		Visibility: lecture.VisibilityPrivate,
	}
	repo := &mockRepo{
		setVisibility: func(_ context.Context, _, _, _ string) (int64, error) {
			return 0, nil // affected=0 — owner_id в WHERE не совпал (чужая)
		},
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return foreignLecture, nil // лекция существует, но принадлежит другому
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	_, err := svc.SetVisibility(context.Background(), "lec-1", "user-1", lecture.VisibilityPublic)
	if err != lecture.ErrNotFound {
		t.Errorf("ошибка = %v, ожидается ErrNotFound (не раскрывать чужую лекцию)", err)
	}
}

// TestService_SetVisibility_Private проверяет снятие с публикации.
func TestService_SetVisibility_Private(t *testing.T) {
	repo := &mockRepo{
		setVisibility: func(_ context.Context, _, _, _ string) (int64, error) {
			return 1, nil
		},
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID:         "lec-1",
				Visibility: lecture.VisibilityPrivate,
			}, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	lec, err := svc.SetVisibility(context.Background(), "lec-1", "user-1", lecture.VisibilityPrivate)
	if err != nil {
		t.Fatalf("SetVisibility private: %v", err)
	}
	if lec.Visibility != lecture.VisibilityPrivate {
		t.Errorf("Visibility = %q, ожидается %q", lec.Visibility, lecture.VisibilityPrivate)
	}
}

// TestService_SetVisibility_UnlistedOnReady проверяет открытие готовой лекции по ссылке.
func TestService_SetVisibility_UnlistedOnReady(t *testing.T) {
	repo := &mockRepo{
		setVisibility: func(_ context.Context, _, _, visibility string) (int64, error) {
			if visibility != string(lecture.VisibilityUnlisted) {
				t.Errorf("SetVisibility visibility = %q, ожидается unlisted", visibility)
			}
			return 1, nil
		},
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID:         "lec-1",
				OwnerID:    "user-1",
				Status:     lecture.StatusReady,
				Visibility: lecture.VisibilityUnlisted,
			}, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	lec, err := svc.SetVisibility(context.Background(), "lec-1", "user-1", lecture.VisibilityUnlisted)
	if err != nil {
		t.Fatalf("SetVisibility unlisted на ready: %v", err)
	}
	if lec.Visibility != lecture.VisibilityUnlisted {
		t.Errorf("Visibility = %q, ожидается %q", lec.Visibility, lecture.VisibilityUnlisted)
	}
}

// TestService_SetVisibility_UnlistedOnProcessing проверяет, что unlisted на не-ready → ErrNotReady.
func TestService_SetVisibility_UnlistedOnProcessing(t *testing.T) {
	repo := &mockRepo{
		setVisibility: func(_ context.Context, _, _, _ string) (int64, error) {
			return 0, nil // affected=0 → статус не ready
		},
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID:         "lec-1",
				OwnerID:    "user-1",
				Status:     lecture.StatusProcessing,
				Visibility: lecture.VisibilityPrivate,
			}, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	_, err := svc.SetVisibility(context.Background(), "lec-1", "user-1", lecture.VisibilityUnlisted)
	if !errors.Is(err, lecture.ErrNotReady) {
		t.Errorf("ошибка = %v, ожидается ErrNotReady", err)
	}
}

// TestService_SetVisibility_Invalid проверяет, что неизвестное значение видимости
// отвергается доменом до обращения к репозиторию.
func TestService_SetVisibility_Invalid(t *testing.T) {
	repo := &mockRepo{
		setVisibility: func(_ context.Context, _, _, _ string) (int64, error) {
			t.Error("SetVisibility репозитория не должен вызываться при невалидном значении")
			return 1, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	for _, vis := range []lecture.Visibility{"shared", "", "PUBLIC"} {
		_, err := svc.SetVisibility(context.Background(), "lec-1", "user-1", vis)
		if !errors.Is(err, lecture.ErrInvalidVisibility) {
			t.Errorf("SetVisibility(%q) ошибка = %v, ожидается ErrInvalidVisibility", vis, err)
		}
	}
}

// TestService_SetVisibility_PrivateNotOwner проверяет: снятие чужой лекции → ErrNotFound.
func TestService_SetVisibility_PrivateNotOwner(t *testing.T) {
	repo := &mockRepo{
		setVisibility: func(_ context.Context, _, _, _ string) (int64, error) {
			return 0, nil // owner_id в WHERE не совпал
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	_, err := svc.SetVisibility(context.Background(), "lec-1", "user-1", lecture.VisibilityPrivate)
	if !errors.Is(err, lecture.ErrNotFound) {
		t.Errorf("ошибка = %v, ожидается ErrNotFound", err)
	}
}

// ─── Тесты Delete ────────────────────────────────────────────────────────────

// TestService_Delete_CoreBeforeRepo проверяет порядок: ядро → строка.
func TestService_Delete_CoreBeforeRepo(t *testing.T) {
	var callOrder []string

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			callOrder = append(callOrder, "FindByID")
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				CoreTaskID: "task-abc",
				Status:     lecture.StatusReady,
			}, nil
		},
		delete_: func(_ context.Context, _, _ string) (int64, error) {
			callOrder = append(callOrder, "Delete")
			return 1, nil
		},
	}
	core := &mockCore{
		deleteTask: func(_ context.Context, _ string) error {
			callOrder = append(callOrder, "DeleteTask")
			return nil
		},
	}
	svc := lecture.NewService(repo, core)
	if err := svc.Delete(context.Background(), "lec-1", "user-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Проверяем порядок: сначала ядро, потом БД
	if len(callOrder) != 3 {
		t.Fatalf("callOrder len = %d, ожидается 3, calls = %v", len(callOrder), callOrder)
	}
	if callOrder[0] != "FindByID" {
		t.Errorf("callOrder[0] = %q, ожидается FindByID", callOrder[0])
	}
	if callOrder[1] != "DeleteTask" {
		t.Errorf("callOrder[1] = %q, ожидается DeleteTask (ядро ПЕРЕД БД)", callOrder[1])
	}
	if callOrder[2] != "Delete" {
		t.Errorf("callOrder[2] = %q, ожидается Delete", callOrder[2])
	}
}

// TestService_Delete_CoreError_NoDBDelete проверяет: ошибка ядра → строка НЕ удаляется.
func TestService_Delete_CoreError_NoDBDelete(t *testing.T) {
	repoDeleted := false

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				CoreTaskID: "task-abc",
			}, nil
		},
		delete_: func(_ context.Context, _, _ string) (int64, error) {
			repoDeleted = true
			return 1, nil
		},
	}
	core := &mockCore{
		deleteTask: func(_ context.Context, _ string) error {
			return fmt.Errorf("ядро недоступно")
		},
	}
	svc := lecture.NewService(repo, core)
	err := svc.Delete(context.Background(), "lec-1", "user-1")
	if err == nil {
		t.Fatal("Delete при ошибке ядра: ожидается ошибка")
	}
	if repoDeleted {
		t.Error("Delete при ошибке ядра: строка БД НЕ должна быть удалена")
	}
}

// ─── Тесты Retry ─────────────────────────────────────────────────────────────

// TestService_Retry_NotFailed проверяет, что retry на не-failed → ErrNotFailed.
func TestService_Retry_NotFailed(t *testing.T) {
	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				Status: lecture.StatusProcessing, // не failed
			}, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	_, err := svc.Retry(context.Background(), "lec-1", "user-1")
	if err == nil {
		t.Fatal("Retry на processing: ожидается ошибка")
	}
	if err != lecture.ErrNotFailed {
		t.Errorf("ошибка = %v, ожидается ErrNotFailed", err)
	}
}

// TestService_Retry_NoSource проверяет retry без источника → ErrNoRetrySource.
func TestService_Retry_NoSource(t *testing.T) {
	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				Status: lecture.StatusFailed,
				S3Key:  "", VideoURL: "", // нет источника
			}, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	_, err := svc.Retry(context.Background(), "lec-1", "user-1")
	if err == nil {
		t.Fatal("Retry без источника: ожидается ошибка")
	}
	if err != lecture.ErrNoRetrySource {
		t.Errorf("ошибка = %v, ожидается ErrNoRetrySource", err)
	}
}

// TestService_Delete_NotOwner проверяет: чужая лекция → ErrNotFound и ядро НЕ трогается.
func TestService_Delete_NotOwner(t *testing.T) {
	coreDeleted := false
	repoDeleted := false

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "other-user",
				CoreTaskID: "task-abc",
				Status:     lecture.StatusReady,
			}, nil
		},
		delete_: func(_ context.Context, _, _ string) (int64, error) {
			repoDeleted = true
			return 0, nil
		},
	}
	core := &mockCore{
		deleteTask: func(_ context.Context, _ string) error {
			coreDeleted = true
			return nil
		},
	}
	svc := lecture.NewService(repo, core)
	err := svc.Delete(context.Background(), "lec-1", "me")
	if err == nil {
		t.Fatal("Delete чужой лекции: ожидается ошибка")
	}
	if err != lecture.ErrNotFound {
		t.Errorf("ошибка = %v, ожидается ErrNotFound", err)
	}
	if coreDeleted {
		t.Error("Delete чужой лекции: ядро (DeleteTask) НЕ должно быть вызвано")
	}
	if repoDeleted {
		t.Error("Delete чужой лекции: repo.Delete НЕ должно быть вызвано")
	}
}

// TestService_Retry_NotOwner проверяет: чужая лекция → ErrNotFound и ядро НЕ трогается.
func TestService_Retry_NotOwner(t *testing.T) {
	coreCreated := false
	repoUpdated := false

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "other-user",
				Status: lecture.StatusFailed,
				S3Key:  "lectures/other-user/audio.mp3",
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, _ string) (int64, error) {
			repoUpdated = true
			return 0, nil
		},
	}
	core := &mockCore{
		createTask: func(_ context.Context, _ lecture.CreateTaskParams) (string, error) {
			coreCreated = true
			return "new-task-xyz", nil
		},
	}
	svc := lecture.NewService(repo, core)
	_, err := svc.Retry(context.Background(), "lec-1", "me")
	if err == nil {
		t.Fatal("Retry чужой лекции: ожидается ошибка")
	}
	if err != lecture.ErrNotFound {
		t.Errorf("ошибка = %v, ожидается ErrNotFound", err)
	}
	if coreCreated {
		t.Error("Retry чужой лекции: ядро (CreateTask) НЕ должно быть вызвано")
	}
	if repoUpdated {
		t.Error("Retry чужой лекции: repo.SetCoreTaskProcessing НЕ должно быть вызвано")
	}
}

// TestService_Retry_Success проверяет успешный retry: CreateTask + SetCoreTaskProcessing.
func TestService_Retry_Success(t *testing.T) {
	var coreTaskIDUsed string

	repo := &mockRepo{
		findByID: func(_ context.Context, id string) (*lecture.Lecture, error) {
			// Первый вызов (для проверки), второй вызов (свежие данные после retry)
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				Status:     lecture.StatusFailed,
				S3Key:      "lectures/user-1/audio.mp3",
				SourceKind: "audio",
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, coreTaskID string) (int64, error) {
			coreTaskIDUsed = coreTaskID
			return 1, nil
		},
	}
	// Захватываем параметры локально (не через пакетный глобал), чтобы ассерт
	// наблюдал именно этот прогон и был устойчив к порядку тестов (-shuffle).
	var gotParams lecture.CreateTaskParams
	core := &mockCore{
		createTask: func(_ context.Context, p lecture.CreateTaskParams) (string, error) {
			gotParams = p
			return "new-task-xyz", nil
		},
	}
	svc := lecture.NewService(repo, core)
	lec, err := svc.Retry(context.Background(), "lec-1", "user-1")
	if err != nil {
		t.Fatalf("Retry: %v", err)
	}
	// Проверяем, что SetCoreTaskProcessing получил новый task ID
	if coreTaskIDUsed != "new-task-xyz" {
		t.Errorf("core_task_id = %q, ожидается %q", coreTaskIDUsed, "new-task-xyz")
	}
	// Статус должен быть processing (findByID возвращает лекцию, статус не меняется в моке,
	// но логика должна вернуть что-то без ошибки)
	_ = lec
	// Регресс: аудио-ретрай не должен форсировать NoSlides — извлечения слайдов
	// из видео там и так нет, форсинг актуален только для видео-источников.
	if gotParams.NoSlides {
		t.Error("audio retry: NoSlides не должен форсироваться в true")
	}
}

// TestService_Retry_VideoDoesNotForceNoSlides проверяет: retry FAILED видео-лекции
// не должен сам гасить извлечение кадров из видео.
func TestService_Retry_VideoDoesNotForceNoSlides(t *testing.T) {
	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				Status:     lecture.StatusFailed,
				VideoURL:   "https://youtube.com/watch?v=abc",
				SourceKind: "video_url",
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, _ string) (int64, error) {
			return 1, nil
		},
	}
	var got lecture.CreateTaskParams
	core := &mockCore{
		createTask: func(_ context.Context, p lecture.CreateTaskParams) (string, error) {
			got = p
			return "new-task-xyz", nil
		},
	}
	svc := lecture.NewService(repo, core)
	if _, err := svc.Retry(context.Background(), "lec-1", "user-1"); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if got.NoSlides {
		t.Error("video retry: NoSlides должен остаться false")
	}
}

// TestService_Retry_AudioDoesNotForceNoSlides — явный регресс-тест: аудио-источник
// (S3Key задан, SourceKind="audio", VideoURL пуст) → NoSlides остаётся false.
func TestService_Retry_AudioDoesNotForceNoSlides(t *testing.T) {
	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				Status:     lecture.StatusFailed,
				S3Key:      "lectures/user-1/audio.mp3",
				SourceKind: "audio",
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, _ string) (int64, error) {
			return 1, nil
		},
	}
	var got lecture.CreateTaskParams
	core := &mockCore{
		createTask: func(_ context.Context, p lecture.CreateTaskParams) (string, error) {
			got = p
			return "new-task-xyz", nil
		},
	}
	svc := lecture.NewService(repo, core)
	if _, err := svc.Retry(context.Background(), "lec-1", "user-1"); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if got.NoSlides {
		t.Error("audio retry: NoSlides должен остаться false")
	}
}

// TestService_Retry_ExistingCoreTask_InPlaceSuccess проверяет, что при наличии core_task_id
// сначала вызывается RetryTask по тому же ID, CreateTask не вызывается, а SetCoreTaskProcessing
// получает исходный task_id (чекпоинты ядра сохраняются).
func TestService_Retry_ExistingCoreTask_InPlaceSuccess(t *testing.T) {
	var retriedID, savedTaskID string
	createCalled := false

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				CoreTaskID: "task-existing-15-of-16",
				Status:     lecture.StatusFailed,
				// Даже без источника в БД in-place retry должен сработать.
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, coreTaskID string) (int64, error) {
			savedTaskID = coreTaskID
			return 1, nil
		},
	}
	core := &mockCore{
		retryTask: func(_ context.Context, coreTaskID string) (string, error) {
			retriedID = coreTaskID
			return coreTaskID, nil
		},
		createTask: func(_ context.Context, _ lecture.CreateTaskParams) (string, error) {
			createCalled = true
			return "dup-task", nil
		},
	}
	svc := lecture.NewService(repo, core)
	if _, err := svc.Retry(context.Background(), "lec-1", "user-1"); err != nil {
		t.Fatalf("Retry in-place: %v", err)
	}
	if retriedID != "task-existing-15-of-16" {
		t.Errorf("RetryTask получил %q, ожидали task-existing-15-of-16", retriedID)
	}
	if savedTaskID != "task-existing-15-of-16" {
		t.Errorf("SetCoreTaskProcessing получил %q, ожидали task-existing-15-of-16", savedTaskID)
	}
	if createCalled {
		t.Error("CreateTask не должен вызываться при успешном RetryTask")
	}
}

// TestService_Retry_ExistingCoreTask_FallbackToCreate проверяет legacy fallback на CreateTask
// при 404/410 (ErrRetryTaskFallback) с сохранением источника.
func TestService_Retry_ExistingCoreTask_FallbackToCreate(t *testing.T) {
	var gotParams lecture.CreateTaskParams
	var savedTaskID string

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				CoreTaskID: "task-expired",
				Status:     lecture.StatusFailed,
				S3Key:      "uploads/u/lec.mp4",
				SourceKind: "video",
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, coreTaskID string) (int64, error) {
			savedTaskID = coreTaskID
			return 1, nil
		},
	}
	core := &mockCore{
		retryTask: func(_ context.Context, _ string) (string, error) {
			return "", lecture.ErrRetryTaskFallback
		},
		createTask: func(_ context.Context, p lecture.CreateTaskParams) (string, error) {
			gotParams = p
			return "task-recreated", nil
		},
	}
	svc := lecture.NewService(repo, core)
	if _, err := svc.Retry(context.Background(), "lec-1", "user-1"); err != nil {
		t.Fatalf("Retry fallback: %v", err)
	}
	if gotParams.S3Key != "uploads/u/lec.mp4" || gotParams.Media != "video" || gotParams.NoSlides {
		t.Errorf("параметры CreateTask = %+v, ожидали старый источник", gotParams)
	}
	if savedTaskID != "task-recreated" {
		t.Errorf("SetCoreTaskProcessing получил %q, ожидали task-recreated", savedTaskID)
	}
}

// TestService_Retry_ExistingCoreTask_FallbackNoSource проверяет: при 404/410 и отсутствии
// источника возвращается ErrNoRetrySource, CreateTask не вызывается.
func TestService_Retry_ExistingCoreTask_FallbackNoSource(t *testing.T) {
	createCalled := false
	repoUpdated := false

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				CoreTaskID: "task-expired",
				Status:     lecture.StatusFailed,
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, _ string) (int64, error) {
			repoUpdated = true
			return 1, nil
		},
	}
	core := &mockCore{
		retryTask: func(_ context.Context, _ string) (string, error) {
			return "", lecture.ErrRetryTaskFallback
		},
		createTask: func(_ context.Context, _ lecture.CreateTaskParams) (string, error) {
			createCalled = true
			return "dup", nil
		},
	}
	svc := lecture.NewService(repo, core)
	_, err := svc.Retry(context.Background(), "lec-1", "user-1")
	if err != lecture.ErrNoRetrySource {
		t.Fatalf("ошибка = %v, ожидали ErrNoRetrySource", err)
	}
	if createCalled || repoUpdated {
		t.Errorf("не ожидались вызовы CreateTask(%v) / SetCoreTaskProcessing(%v)", createCalled, repoUpdated)
	}
}

// TestService_Retry_NoDuplicateOnNonFallbackErrors проверяет: при 409, 5xx, сетевой ошибке
// и подмене task_id CreateTask и SetCoreTaskProcessing НЕ вызываются.
func TestService_Retry_NoDuplicateOnNonFallbackErrors(t *testing.T) {
	cases := []struct {
		name      string
		retryTask func(ctx context.Context, id string) (string, error)
		wantErrIs error
	}{
		{
			name: "conflict_409",
			retryTask: func(_ context.Context, _ string) (string, error) {
				return "", lecture.ErrNotFailed
			},
			wantErrIs: lecture.ErrNotFailed,
		},
		{
			name: "core_5xx",
			retryTask: func(_ context.Context, _ string) (string, error) {
				return "", fmt.Errorf("coreclient: неожиданный код от ядра на retry: 503")
			},
		},
		{
			name: "network_error",
			retryTask: func(_ context.Context, _ string) (string, error) {
				return "", fmt.Errorf("dial tcp: connection refused")
			},
		},
		{
			name: "mismatched_task_id",
			retryTask: func(_ context.Context, _ string) (string, error) {
				return "some-other-task-id", nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			createCalled := false
			repoUpdated := false
			repo := &mockRepo{
				findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
					return &lecture.Lecture{
						ID: "lec-1", OwnerID: "user-1",
						CoreTaskID: "task-existing",
						Status:     lecture.StatusFailed,
						S3Key:      "uploads/u/lec.mp3",
						SourceKind: "audio",
					}, nil
				},
				setCoreTaskProcessing: func(_ context.Context, _, _, _ string) (int64, error) {
					repoUpdated = true
					return 1, nil
				},
			}
			core := &mockCore{
				retryTask: tc.retryTask,
				createTask: func(_ context.Context, _ lecture.CreateTaskParams) (string, error) {
					createCalled = true
					return "dup", nil
				},
			}
			svc := lecture.NewService(repo, core)
			_, err := svc.Retry(context.Background(), "lec-1", "user-1")
			if err == nil {
				t.Fatal("ожидалась ошибка")
			}
			if tc.wantErrIs != nil && err != tc.wantErrIs {
				t.Errorf("ошибка = %v, ожидали %v", err, tc.wantErrIs)
			}
			if createCalled {
				t.Error("CreateTask НЕ должен вызываться (риск дубля)")
			}
			if repoUpdated {
				t.Error("SetCoreTaskProcessing НЕ должен вызываться")
			}
		})
	}
}

// TestService_Retry_NotOwnerWithCoreTaskID проверяет: чужая лекция с core_task_id → ErrNotFound,
// ядро (ни RetryTask, ни CreateTask) не трогается.
func TestService_Retry_NotOwnerWithCoreTaskID(t *testing.T) {
	retryCalled := false
	createCalled := false

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "other-user",
				CoreTaskID: "task-foreign",
				Status:     lecture.StatusFailed,
				S3Key:      "uploads/other/a.mp3",
			}, nil
		},
	}
	core := &mockCore{
		retryTask: func(_ context.Context, _ string) (string, error) {
			retryCalled = true
			return "task-foreign", nil
		},
		createTask: func(_ context.Context, _ lecture.CreateTaskParams) (string, error) {
			createCalled = true
			return "dup", nil
		},
	}
	svc := lecture.NewService(repo, core)
	_, err := svc.Retry(context.Background(), "lec-1", "me")
	if err != lecture.ErrNotFound {
		t.Fatalf("ошибка = %v, ожидали ErrNotFound", err)
	}
	if retryCalled || createCalled {
		t.Errorf("ядро не должно вызываться для чужой лекции: retry=%v create=%v", retryCalled, createCalled)
	}
}

// TestService_Retry_ConcurrentRace_NoDuplicate проверяет, что параллельные вызовы Retry
// для одной лекции (в т.ч. в ветке fallback на CreateTask) не создают дублей в ядре.
func TestService_Retry_ConcurrentRace_NoDuplicate(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var retryCalls atomic.Int32
	var createCalls atomic.Int32
	var status atomic.Value
	status.Store(lecture.StatusFailed)

	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				CoreTaskID: "task-old",
				Status:     status.Load().(lecture.Status),
				S3Key:      "uploads/u/a.mp3",
				SourceKind: "audio",
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, _ string) (int64, error) {
			if status.Swap(lecture.StatusProcessing) == lecture.StatusFailed {
				return 1, nil
			}
			return 0, nil
		},
	}
	core := &mockCore{
		retryTask: func(_ context.Context, _ string) (string, error) {
			if retryCalls.Add(1) == 1 {
				close(started)
				<-release
			}
			return "", lecture.ErrRetryTaskFallback
		},
		createTask: func(_ context.Context, _ lecture.CreateTaskParams) (string, error) {
			createCalls.Add(1)
			return "task-new-single", nil
		},
	}

	svc := lecture.NewService(repo, core)
	var wg sync.WaitGroup
	errs := make([]error, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		_, errs[0] = svc.Retry(context.Background(), "lec-1", "user-1")
	}()

	<-started

	// Чужой пользователь во время активного retry получает ErrNotFound и не мешает владельцу.
	if _, err := svc.Retry(context.Background(), "lec-1", "stranger"); err != lecture.ErrNotFound {
		t.Errorf("чужой пользователь во время retry получил %v, ожидали ErrNotFound", err)
	}

	// Второй параллельный запрос от владельца сразу получает ErrNotFailed без похода в ядро.
	secondDone := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(secondDone)
		_, errs[1] = svc.Retry(context.Background(), "lec-1", "user-1")
	}()
	<-secondDone
	close(release)
	wg.Wait()

	if errs[0] != nil {
		t.Fatalf("первый Retry должен завершиться успешно, получили %v", errs[0])
	}
	if errs[1] != lecture.ErrNotFailed {
		t.Fatalf("второй параллельный Retry = %v, ожидали ErrNotFailed", errs[1])
	}
	if retryCalls.Load() != 1 || createCalls.Load() != 1 {
		t.Fatalf("ожидали ровно 1 RetryTask и 1 CreateTask, получили retry=%d create=%d",
			retryCalls.Load(), createCalls.Load())
	}
}

// TestService_Retry_DBRaceAffectedZero проверяет, что если между FindByID и SetCoreTaskProcessing
// статус в БД уже перешёл из failed в processing (affected=0), возвращается ErrNotFailed.
func TestService_Retry_DBRaceAffectedZero(t *testing.T) {
	calls := 0
	repo := &mockRepo{
		findByID: func(_ context.Context, _ string) (*lecture.Lecture, error) {
			calls++
			st := lecture.StatusFailed
			if calls >= 2 {
				st = lecture.StatusProcessing
			}
			return &lecture.Lecture{
				ID: "lec-1", OwnerID: "user-1",
				CoreTaskID: "task-1",
				Status:     st,
			}, nil
		},
		setCoreTaskProcessing: func(_ context.Context, _, _, _ string) (int64, error) {
			return 0, nil
		},
	}
	svc := lecture.NewService(repo, &mockCore{})
	_, err := svc.Retry(context.Background(), "lec-1", "user-1")
	if err != lecture.ErrNotFailed {
		t.Fatalf("ошибка = %v, ожидали ErrNotFailed", err)
	}
}
