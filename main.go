package main

import (
	"fmt"       // форматированный вывод в консоль (Printf)
	"strings"   // работа со строками: TrimSpace (обрезка пробелов), TrimPrefix (отрезание префикса)
	"time"      // константы времени (2 * time.Second) для лимитера запросов

	"github.com/gocolly/colly/v2" // фреймворк для веб-скрапинга: загрузка страниц + парсинг HTML по CSS-селекторам
	"go.uber.org/zap"             // высокопроизводительный структурированный логгер (JSON-поля вместо fmt.Println)
)

// Category описывает одну категорию книг на сайте.
// Указатель на структуру (*Category) используется, чтобы не копировать
// объект при каждом append в слайс.
type Category struct {
	Name string // название категории, например "Science"
	Href string // абсолютная ссылка на страницу категории
}

// Book описывает одну книгу.
type Book struct {
	Title        string // полное название книги
	Price        string // цена в том виде, как на сайте: "£23.88"
	Availability string // статус наличия: "In stock"
	Rating       string // рейтинг из CSS-класса: "One", "Three", "Five"
	URL          string // абсолютная ссылка на страницу книги
}

// main — точка входа программы.
// Общая логика: получить список категорий с главной страницы,
// затем для каждой категории собрать первые 10 книг и вывести их.
func main() {
	// Логгер в режиме разработки: цветной, читаемый вывод.
	// Второе возвращаемое значение — error — игнорируется ("_"),
	// потому что NewDevelopment падает только при некорректных опциях,
	// а их тут нет. В продакшене ошибку лучше проверять.
	logger, _ := zap.NewDevelopment()

	// defer откладывает вызов Sync до выхода из main.
	// zap буферизует записи, и без Sync часть логов могла бы не успеть записаться.
	defer logger.Sync()

	// Шаг 1: парсим главную страницу и собираем категории
	categories := GetCategoryList(logger)
fmt.Println("step")
	// Шаг 2: проходим по каждой категории
	for _, cat := range categories {
		// Логируем, какая категория обрабатывается (zap.String — типизированное поле лога)
		logger.Info("Парсинг категории", zap.String("category", cat.Name))

		// Шаг 3: собираем книги категории, максимум 10 штук
		books, err := GetBookList(cat.Href, 10, logger)
		if err != nil {
			// Если что-то пошло не так — логируем и переходим к следующей категории,
			// не прерывая всю программу (continue)
			logger.Error("Ошибка при получении книг", zap.Error(err))
			continue
		}
		// Шаг 4: выводим результаты в консоль
		for _, b := range books {
			fmt.Printf("Название: %s | Цена: %s | Наличие: %s | Рейтинг: %s | URL: %s\n",
				b.Title, b.Price, b.Availability, b.Rating, b.URL)
		}
	}
}

// GetCategoryList загружает главную страницу сайта и извлекает ссылки
// на все категории из бокового меню. Возвращает слайс указателей на Category.
func GetCategoryList(logger *zap.Logger) []*Category {
	// Слайс, в который обработчик будет складывать категории.
	// Обратите внимание: он объявлен ДО регистрации обработчика,
	// чтобы замыкание (closure) могло в него писать.
	var categories []*Category

	// Общий коллектор со своими настройками (см. initColly)
	c := initColly()

	// OnHTML регистрирует колбэк: он будет вызван на КАЖДЫЙ HTML-элемент,
	// который совпадает с CSS-селектором ".side_categories ul li ul li a".
	// Этот селектор достаёт ссылки категорий из вложенных списков бокового меню.
	c.OnHTML(".side_categories ul li ul li a", func(e *colly.HTMLElement) {
		// e.Attr("href") — значение атрибута href ссылки (относительный путь)
		href := e.Attr("href")

		// e.Text — текст внутри ссылки (название категории);
		// TrimSpace убирает пробелы и переносы строк вокруг текста
		name := strings.TrimSpace(e.Text)

		// Добавляем категорию в слайс.
		// AbsoluteURL достраивает полный URL из относительного пути
		// на основе адреса текущей загруженной страницы
		categories = append(categories, &Category{
			Name: name,
			Href: e.Request.AbsoluteURL(href),
		})
	})

	// Visit скачивает страницу и запускает парсинг:
	// Colly находит все совпавшие элементы и по очереди вызывает колбэк.
	// Возвращаемую ошибку здесь игнорируем (а зря — см. «Замечания» ниже).
	c.Visit("https://books.toscrape.com/")

	// К моменту возврата Visit уже завершился, слайс заполнен.
	logger.Info("Категории получены", zap.Int("count", len(categories)))
	return categories
}

// GetBookList загружает страницу категории и извлекает книги,
// но не больше maxBooks. Возвращает слайс книг и ошибку.
func GetBookList(url string, maxBooks int, logger *zap.Logger) ([]*Book, error) {
	var books []*Book // накопитель книг
	count := 0        // счётчик уже добавленных книг

	c := initColly()

	// Колбэк срабатывает на каждый <article class="product_pod"> —
	// это карточка книги в каталоге
	c.OnHTML("article.product_pod", func(e *colly.HTMLElement) {
		// Лимитер: если уже набрали maxBooks книг — молча пропускаем
		// все остальные карточки на странице
		if count >= maxBooks {
			return
		}

		// <h3 a title="..."> — атрибут title содержит ПОЛНОЕ название книги
		// (текст самой ссылки часто обрезан из-за CSS-ограничения ширины)
		title := e.ChildAttr("h3 a", "title")

		// href ссылки — относительный путь до страницы книги
		href := e.ChildAttr("h3 a", "href")

		// Текст элемента с классом price_color — цена
		price := e.ChildText(".price_color")

		// Статус наличия: "In stock" или "Out of stock" (на этом сайте
		// он лежит в <p class="instock availability"> или <p class="availability">)
		availability := strings.TrimSpace(e.ChildText(".availability"))

		// Рейтинг на сайте закодирован не текстом, а CSS-классом:
		// <p class="star-rating Three"> означает 3 звезды.
		// Берём весь атрибут class и отрезаем префикс "star-rating " —
		// остаётся только слово "Three"
		ratingClass := e.ChildAttr("p.star-rating", "class")
		rating := strings.TrimPrefix(ratingClass, "star-rating ")

		// Собираем структуру и кладём в слайс
		books = append(books, &Book{
			Title:        title,
			Price:        price,
			Availability: availability,
			Rating:       rating,
			URL:          e.Request.AbsoluteURL(href),
		})

		count++ // увеличиваем счётчик только после успешного добавления
	})

	// Загружаем страницу категории (соблюдая лимит скорости из initColly)
	c.Visit(url)

	// Возвращаем книги; всегда nil в качестве ошибки —
	// реальную ошибку Visit тут тоже не проверяют
	return books, nil
}

// initColly — фабрика коллекторов: единые настройки для всех запросов.
// Используется и для парсинга категорий, и для парсинга книг.
func initColly() *colly.Collector {
	// AllowedDomains — «белый список» доменов: если на странице
	// встретится ссылка на чужой сайт, Colly на неё не пойдёт.
	// Это защита от случайного выхода за пределы целевого сайта.
	c := colly.NewCollector(
		colly.AllowedDomains("books.toscrape.com"),
	)

	// Limit — ограничитель частоты запросов («вежливый» скрапинг).
	c.Limit(&colly.LimitRule{
		DomainGlob:  "books.toscrape.com", // правило действует для этого домена
		Delay:       2 * time.Second,      // минимальная пауза между запросами — 2 секунды
		RandomDelay: 1 * time.Second,      // плюс случайная добавка от 0 до 1 секунды
	})

	return c
}
