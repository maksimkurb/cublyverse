package instagram

// User-facing texts (docs/INSTAGRAM_VIDEO.md section 2.5).
const (
	textLoading     = "⏳ Скачиваю видео…"
	textHint        = "Пришлите ссылку на видео: @%s https://www.instagram.com/reel/…"
	textShareLink   = "Не могу открыть короткую ссылку. Откройте её и пришлите адрес вида instagram.com/reel/…"
	textUnsupported = "Умею скачивать только рилсы и видео из постов."
	textNoVideo     = "В этом посте нет видео."
	textUnavailable = "Не удалось открыть видео. Возможно, оно удалено, закрыто или доступно только после входа."
	textRateLimited = "Instagram временно не отдаёт видео. Попробуйте через 10 минут."
	textTooLarge    = "Видео слишком большое: в Telegram можно отправить до 50 МБ."
	textFailed      = "Не получилось скачать видео. Попробуйте позже."
	textUserLimit   = "Слишком много видео подряд. Попробуйте через %d мин."
	textQueueFull   = "Сейчас много запросов. Попробуйте через пару минут."
	textBlocked     = "Откройте личный чат со мной и нажмите «Старт», потом повторите."
	textStranger    = "Скачиваю видео только для своих пользователей."
	textInterrupted = "Загрузка прервалась. Отправьте ссылку ещё раз."

	textInlineHint  = "Вставьте ссылку на рилс из Instagram"
	textInlineShare = "Нужен адрес вида instagram.com/reel/…"
	textInlineLogin = "Сначала войдите в личном чате со мной"
	textInlineTitle = "Отправить видео"
	textInlineAbout = "Нажмите: сообщение станет видео через несколько секунд"
	textInlineReady = "Видео готово, придёт сразу"
	textInlineOpen  = "Открыть в Instagram"

	captionAuthor  = `🎬 @%s · <a href="%s">Instagram</a>`
	captionUnknown = `🎬 <a href="%s">Видео из Instagram</a>`
	captionSlide   = "Видео %d из %d"
	captionSilent  = "🔇 Без звука: так видео отдал Instagram"
)
