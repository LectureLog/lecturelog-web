package lecture

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// maxTitleLen — максимальная длина заголовка лекции в символах.
const maxTitleLen = 200

// List возвращает лекции пользователя ownerID, упорядоченные по дате обновления.
func (s *Service) List(ctx context.Context, ownerID string) ([]Lecture, error) {
	lectures, err := s.repo.ListByOwner(ctx, ownerID)
	if err != nil {
		return nil, fmt.Errorf("lecture: List: %w", err)
	}
	return lectures, nil
}

// Rename переименовывает лекцию lectureID пользователя ownerID.
// Trim + валидация: непустой, ≤maxTitleLen символов.
func (s *Service) Rename(ctx context.Context, lectureID, ownerID, title string) (Lecture, error) {
	// Валидация: trim пробелов, проверка непустоты и длины
	title = strings.TrimSpace(title)
	if title == "" {
		return Lecture{}, errors.New("lecture: заголовок не может быть пустым")
	}
	if len([]rune(title)) > maxTitleLen {
		return Lecture{}, fmt.Errorf("lecture: заголовок слишком длинный (max %d символов)", maxTitleLen)
	}

	affected, err := s.repo.Rename(ctx, lectureID, ownerID, title)
	if err != nil {
		return Lecture{}, fmt.Errorf("lecture: Rename: %w", err)
	}
	if affected == 0 {
		return Lecture{}, ErrNotFound
	}

	// Возвращаем свежие данные
	updated, err := s.repo.FindByID(ctx, lectureID)
	if err != nil {
		return Lecture{}, fmt.Errorf("lecture: Rename FindByID: %w", err)
	}
	if updated == nil {
		return Lecture{}, ErrNotFound
	}
	return *updated, nil
}

// SetVisibility меняет видимость лекции.
// Для public и unlisted: лекция должна быть в статусе ready (иначе ErrNotReady).
// Для private: снятие с публикации в любой момент; published_at не обнуляем.
// Неизвестное значение видимости — ErrInvalidVisibility (400 на границе HTTP).
func (s *Service) SetVisibility(ctx context.Context, lectureID, ownerID string, vis Visibility) (Lecture, error) {
	switch vis {
	case VisibilityPrivate, VisibilityUnlisted, VisibilityPublic:
	default:
		return Lecture{}, ErrInvalidVisibility
	}

	affected, err := s.repo.SetVisibility(ctx, lectureID, ownerID, string(vis))
	if err != nil {
		return Lecture{}, fmt.Errorf("lecture: SetVisibility: %w", err)
	}
	if affected == 0 {
		if vis == VisibilityPublic || vis == VisibilityUnlisted {
			// Нужно различить: лекция не существует/чужая vs существует но не ready.
			// FindByID без фильтра owner_id невозможен через Repository.
			// Используем FindByID — адаптер вернёт то, что принадлежит или что нашлось.
			// Если возвращает nil — лекции нет или нет прав (ErrNotFound).
			// Если есть и статус != ready — ErrNotReady.
			existing, ferr := s.repo.FindByID(ctx, lectureID)
			if ferr != nil {
				return Lecture{}, fmt.Errorf("lecture: SetVisibility FindByID: %w", ferr)
			}
			if existing == nil {
				return Lecture{}, ErrNotFound
			}
			// Проверка владельца ДО раскрытия статуса: чужую лекцию не отличить
			// от несуществующей (анти-перебор ID — как в Delete/Retry).
			if existing.OwnerID != ownerID {
				return Lecture{}, ErrNotFound
			}
			if existing.Status != StatusReady {
				return Lecture{}, ErrNotReady
			}
			// Лекция своя и ready, но affected=0 — недостижимая ветка (defensive).
			return Lecture{}, ErrNotFound
		}
		// private: affected=0 → не найдена или не его
		return Lecture{}, ErrNotFound
	}

	// Возвращаем свежие данные
	updated, err := s.repo.FindByID(ctx, lectureID)
	if err != nil {
		return Lecture{}, fmt.Errorf("lecture: SetVisibility FindByID: %w", err)
	}
	if updated == nil {
		return Lecture{}, ErrNotFound
	}
	return *updated, nil
}

// Delete удаляет лекцию. Сначала сигнализирует ядру (если есть core_task_id),
// затем удаляет строку из БД. Ошибка ядра прерывает операцию.
func (s *Service) Delete(ctx context.Context, lectureID, ownerID string) error {
	// Шаг 1: загружаем лекцию (проверка прав + получаем core_task_id)
	lec, err := s.repo.FindByID(ctx, lectureID)
	if err != nil {
		return fmt.Errorf("lecture: Delete FindByID: %w", err)
	}
	if lec == nil {
		return ErrNotFound
	}
	// Проверка владельца ДО обращения к ядру (нельзя трогать чужую задачу)
	if lec.OwnerID != ownerID {
		return ErrNotFound
	}

	// Шаг 2: удаляем задачу из ядра ПЕРЕД удалением строки (§8)
	if lec.CoreTaskID != "" {
		if err := s.core.DeleteTask(ctx, lec.CoreTaskID); err != nil {
			return fmt.Errorf("lecture: Delete core.DeleteTask: %w", err)
		}
	}

	// Шаг 3: удаляем строку из БД
	affected, err := s.repo.Delete(ctx, lectureID, ownerID)
	if err != nil {
		return fmt.Errorf("lecture: Delete repo.Delete: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// Retry повторно запускает обработку лекции со статусом failed.
func (s *Service) Retry(ctx context.Context, lectureID, ownerID string) (Lecture, error) {
	// Захватываем ключ до чтения статуса, чтобы второй клик не повторил создание задачи.
	key := [2]string{ownerID, lectureID}
	_, duplicate := s.retrying.LoadOrStore(key, struct{}{})
	if !duplicate {
		defer s.retrying.Delete(key)
	}

	lec, err := s.repo.FindByID(ctx, lectureID)
	if err != nil {
		return Lecture{}, fmt.Errorf("lecture: Retry FindByID: %w", err)
	}
	if lec == nil {
		return Lecture{}, ErrNotFound
	}
	// Проверка владельца ДО обращения к ядру (нельзя пересоздавать/перезапускать чужую задачу)
	if lec.OwnerID != ownerID {
		return Lecture{}, ErrNotFound
	}
	if duplicate || lec.Status != StatusFailed {
		return Lecture{}, ErrNotFailed
	}

	taskID := lec.CoreTaskID
	if taskID != "" {
		retriedID, retryErr := s.core.RetryTask(ctx, taskID)
		switch {
		case errors.Is(retryErr, ErrRetryTaskFallback):
			taskID = ""
		case errors.Is(retryErr, ErrNotFailed):
			return Lecture{}, ErrNotFailed
		case retryErr != nil:
			return Lecture{}, fmt.Errorf("lecture: Retry core.RetryTask: %w", retryErr)
		case retriedID != taskID:
			return Lecture{}, fmt.Errorf("lecture: Retry core.RetryTask: неожиданный task_id %q вместо %q", retriedID, taskID)
		}
	}

	// Новая задача допустима только при отсутствии старой или её сохранённого входа.
	if taskID == "" {
		if lec.S3Key == "" && lec.VideoURL == "" {
			return Lecture{}, ErrNoRetrySource
		}
		params := CreateTaskParams{
			S3Key:    lec.S3Key,
			VideoURL: lec.VideoURL,
			Media:    lec.SourceKind,
		}
		newTaskID, cerr := s.core.CreateTask(ctx, params)
		if cerr != nil {
			return Lecture{}, fmt.Errorf("lecture: Retry core.CreateTask: %w", cerr)
		}
		taskID = newTaskID
	}

	affected, err := s.repo.SetCoreTaskProcessing(ctx, lectureID, ownerID, taskID)
	if err != nil {
		return Lecture{}, fmt.Errorf("lecture: Retry SetCoreTaskProcessing: %w", err)
	}
	updated, err := s.repo.FindByID(ctx, lectureID)
	if err != nil {
		return Lecture{}, fmt.Errorf("lecture: Retry FindByID fresh: %w", err)
	}
	if updated == nil || updated.OwnerID != ownerID {
		return Lecture{}, ErrNotFound
	}
	if affected == 0 {
		return Lecture{}, ErrNotFailed
	}
	return *updated, nil
}
