package worker

import (
	"testing"
	"time"

	"github.com/k46vwczbbr-alt/go-parser-books/pkg/cache"
	"go.uber.org/zap"
)

// TestCategoryWorkerStart проверяет корректность парсинга категорий
func TestCategoryWorkerStart(t *testing.T) {
	logger := zap.NewNop()             // no-op логгер для тестов
	memCache := cache.NewMemoryCache() // новый кеш в памяти
	categoryWorker := NewCategoryWorker(logger, 5, time.Second*10, memCache)

	// Запуск парсинга категорий
	categories, err := categoryWorker.Start()
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	// Проверка, что получили хотя бы одну категорию
	if len(categories) == 0 {
		t.Errorf("Expected at least one category, got %d", len(categories))
	}
}

// TestCategoryCacheDedup проверяет, что кеш отсеивает повторно встреченные категории
// TestCategoryCacheDedup проверяет, что кеш отсеивает повторно встреченные категории
func TestCategoryCacheDedup(t *testing.T) {
	logger := zap.NewNop()
	memCache := cache.NewMemoryCache()

	// Первый прогон: категории собираются
	categoryWorker := NewCategoryWorker(logger, 5, time.Second*10, memCache)
	first, err := categoryWorker.Start()
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if len(first) == 0 {
		t.Fatalf("Expected at least one category on first run, got %d", len(first))
	}

	// Второй прогон: свежий воркер (новый Collector), но тот же кеш.
	// colly без нового коллектора вернул бы "URL already visited"
	categoryWorker2 := NewCategoryWorker(logger, 5, time.Second*10, memCache)
	second, err := categoryWorker2.Start()
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	// Всё уже в кеше — должно вернуться 0 категорий
	if len(second) != 0 {
		t.Errorf("Expected 0 categories on second run (cache dedup), got %d", len(second))
	}
}
