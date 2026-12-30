# Дизайн-код

Обязателен для любого изменения в `web/`. Палитра, шрифты, Куби и шапка разделов описаны в `docs/WEBAPP.md`; здесь — размеры и компоненты. Образец списка — `features/reminders/TodoPanel.tsx`.

## 0. Порядок работы

1. Найди в таблице компонентов тот, что решает задачу. Используй его без своих стилей.
2. Не хватает варианта — добавь его в `ui/` (проп или модификатор), а не в CSS раздела, и допиши строку сюда.
3. CSS раздела (`features/<x>/*.css`) — только то, что есть в одном этом разделе: график, коллаж, режим готовки. И только расположение, не вид общих элементов.
4. Проверь на 390px и на ширине от 860px, в светлой и тёмной теме. Запусти `make check`.

## 1. Токены (`ui/kubi/tokens.css`)

| Группа | Токены |
|---|---|
| Отступы | `--sp-1: 4px`, `--sp-2: 8px`, `--sp-3: 12px`, `--sp-4: 16px`, `--sp-5: 20px`, `--sp-6: 24px`; `--sheet-side: var(--sp-5)` |
| Скругления | `--r-s: 8px` (флажок, значок), `--r-m: 14px` (кнопка, поле, чип, карточка), `--r-l: 28px` (белый лист, окно); `50%` — фото и аватар |
| Шрифт | `--fs-xs: 12px`, `--fs-s: 14px`, `--fs-m: 15px`, `--fs-l: 17px`, `--fs-xl: 20px`, `--fs-hero: 29px` |
| Насыщенность | 400 текст, 500 название, 600 кнопка и значение, 700 только `--font-display` |
| Высоты | `--h-control: 44px`, `--h-main: 52px`, `--h-row: 52px` (одна строка текста), `--h-row-2: 60px` (с подписью или картинкой) |
| Цвета | только `--kb-*` и `--accent*`, `--ok*`, `--warn*`, `--danger*` |

Кнопка добавления `AddButton` — 48px, кнопка в шапке (`HeroButton`) — 52px. Свои числа не нужны: общие компоненты уже в этих размерах.

## 2. Компоненты

| Задача | Бери | Не делай |
|---|---|---|
| Экран раздела | `HeroHeader` (вложенный экран — с `back`) | свой заголовок страницы, кнопку «← Назад» в листе |
| Вкладки раздела | `SectionTabs` | |
| Список | `ul.kb-rows` > `li.kb-row` | `.card`, `.card-list`, своя сетка строки |
| Группа | `h2.kb-group` | `.page__subtitle`, `.page__heading` |
| Добавить | `AddButton` над списком | «+» без слов, `<Button>` с плюсом |
| Быстрый ввод названием | `AskField` в нижней панели | поле добавления наверху листа |
| Найти | `SearchField` | поле с видимой подписью, сворачиваемый поиск |
| Переключить вид (2–4) | `Segmented` | `Segmented` как фильтр из многих значений |
| Фильтр, быстрый выбор | `Chips` | ряд `Button size="s"` |
| Число ± | `Stepper` | свои кнопки «−»/«+» |
| Действие | `Button` `primary` / `outline` / `danger`; в строке текста `.kb-link` | `solid`, `ghost`, `size="s"` |
| Действия элемента | `Menu` («⋯», без рамки) | ряд кнопок в строке |
| Форма, выбор поверх экрана | `Sheet` с `footer` | свой липкий низ с отрицательными margin |
| Сколько есть или сделано (доля) | `FillRing`, 28px, толщина 5px; материал без фото — с точкой его цвета внутри | квадратик с заливкой (`FillCube`); кольцо вместо флажка |
| Состояние | `Badge` | `.pill`, `.scope-chip`, только цветом |
| Загрузка / пусто / ошибка | `Skeleton` / `EmptyState` / `Notice tone="error"` + `.kb-link` «Повторить» | «Загрузка…» абзацем, своя плашка |

## 2.1. Как вызывать

Всё, кроме `FillRing` (`ui/kubi/Kubi`), берётся из `ui/controls`. Стили компонентов подключены в `main.tsx`; строки и заголовки групп — `import "../../ui/rows.css"` в экране раздела.

**Боковое поле.** Компоненты его не несут. Прямой ребёнок белого листа (`HeroHeader`) получает его сам: `SearchField`, `Chips`, `Segmented`, `EmptyState`, `Skeleton`, `.kb-rows`, `.kb-group`. Всё остальное (кнопки, `AddButton`, `Notice`, `Stepper`) кладётся в `.kb-stack`; в окне поле даёт само окно.

### Кнопки

```tsx
<Button variant="primary" big block>Сохранить</Button>   // главная: 52px, 17px
<Button onClick={share}>Поделиться</Button>              // outline: 44px, 15px
<Button variant="danger">Отключить</Button>
<button type="button" className="kb-link">Повторить</button>
<button type="button" className="kb-link kb-link--danger">Удалить</button>
<button type="button" className="cv-iconbtn" aria-label="Настройки"><IconSettings /></button>  // 44×44, без рамки
<AddButton onClick={add}>Добавить в запасы</AddButton>
<div className="cv-adds"><AddButton aria-label="Добавить блюдо">Блюдо</AddButton><AddButton aria-label="Добавить перекус">Перекус</AddButton></div>
```

`Button` также принимает `loading` и всё, что принимает `<button>`. Текст кнопок не переносится.

### Поиск, выбор, числа

```tsx
<SearchField label="Поиск в каталоге" value={q} onChange={setQ}>
  <Menu label="Действия со списком" items={items} />   {/* необязательно: что стоит справа */}
</SearchField>
```

`label` — доступное имя и заготовка подсказки («Поиск в каталоге…»); ещё есть `placeholder`, `inputRef`, `autoFocus`, `maxLength`. Крестик «Очистить поиск» появляется сам.

```tsx
<Segmented label="Вид" value={view} options={[{ value: "week", label: "Неделя" }, { value: "all", label: "Все" }]} onChange={setView} />

// фильтр: выбран один; повторное нажатие тоже приходит в onChange
<Chips label="Категория" value={category} options={[{ value: "beads", label: "Бисер" }]} onChange={(next) => setCategory(next === category ? null : next)} />
// несколько; columns — равные колонки (дни недели), wrap — перенос вместо прокрутки
<Chips label="Дни недели" multiple columns={7} value={days} onChange={setDays} options={[{ value: 1, label: "Пн", ariaLabel: "Понедельник" }]} />
// быстрый ввод без выбранного состояния: value не передаём
<Chips label="Изменить на несколько граммов" columns={6} options={[{ value: 5, label: "+5" }]} onChange={(delta) => step(delta)} />

// с вводом (onChange) и только показ; шаг считает экран
<Stepper label="Количество, г" value={qty} onStep={(dir) => setQty(stepQty(qty, dir))} onChange={setQty} />
<Stepper label="Порций" value={portionsLabel(n)} onStep={(dir) => setN(n + dir)} decrementDisabled={n <= 1} />
```

У `Stepper` есть `hideLabel`, `disabled`, `incrementDisabled`, `decrementLabel` / `incrementLabel` (по умолчанию «Меньше: …» / «Больше: …»), `big` (52px, для готовки), `inputMode`, `placeholder`.

### Окно

```tsx
<Sheet
  title="Изменить остаток"
  onClose={close}
  footer={<Button type="submit" form="stock-form" variant="primary" big block>Сохранить</Button>}
  deleteAction={{ label: "Удалить из запасов", onClick: remove, loading: removing }}
>
  <form id="stock-form" className="cv-form" onSubmit={save}>…</form>
</Sheet>
```

`footer` стоит внизу и не уезжает при прокрутке; он вне формы, поэтому кнопке отправки нужен `form="…"`. `deleteAction` — красная ссылка под главной кнопкой (`label`, `onClick`, `disabled`, `loading`). Ни липкого низа, ни отрицательных `margin` в разделе не нужно. Остальные пропы — `heading`, `className`, `swipeGuard`.

### Строка

```tsx
<h2 className="kb-group">Бисер</h2>
<ul className="kb-rows">
  <li className="kb-row">
    <span className="kb-row__lead"><FillRing fill={0.3} color={hex} dot label="мало" /></span>
    <button type="button" className="kb-row__main" onClick={open}>
      <span className="kb-row__title">Название</span>
      <span className="kb-row__sub">одна подпись</span>
    </button>
    <span className="kb-row__value">5 г</span>
  </li>
</ul>
```

| Нужно | Разметка |
|---|---|
| Колонка лида 28px | флажок (`Checkbox`), `FillRing` или `<svg>` прямо в `.kb-row__lead` — ширина подбирается сама; иначе `.kb-row__lead--check` / `--icon` / `--ring` |
| Колонка 48px (по умолчанию) | картинка в `.kb-row__lead` (`<img>` или любой элемент с `.kb-row__lead--picture`, 48×48, круг) или время (`--time`) |
| Картинки и кольца в одном списке | `ul.kb-rows.kb-rows--picture`: все строки 48px, мелкое по центру колонки |
| Без лида | не пиши `.kb-row__lead`: `.kb-row__main` первым ребёнком |
| Высота | 52px; 60px сама, когда есть `.kb-row__sub` или картинка |
| Длинный текст | по умолчанию многоточие; текст, написанный человеком, — `.kb-row__title--wrap` / `.kb-row__sub--wrap` |
| Хвост | `.kb-row__value`; две строчки — `--stack` с `<small>`; «›» — `<span className="kb-row__chevron" aria-hidden="true" />`; `Switch` и `Menu` — прямо в строке |

### Кольцо, значок, состояния

```tsx
<FillRing fill={0.6} />                                  // доля 0..1, цвет раздела, 28px
<FillRing fill={0.3} color={item.color_hex} dot label="мало" />  // материал без фото
<Badge>Частная</Badge>
<Badge tone="warn">скоро</Badge>                          // neutral | accent | ok | warn | danger
<Skeleton rows={4} />                                     // card — высокие заглушки
<EmptyState title="Дома пусто">Добавьте первое — достаточно названия.</EmptyState>
<Notice tone="error"><span>Не удалось загрузить: {error} <button type="button" className="kb-link" onClick={retry}>Повторить</button></span></Notice>
```

`FillRing` без `label` декоративен (скрыт от чтения с экрана).

### Старое, пока не убрано из разделов

`Button size="s"` (только уже поля по бокам), `variant="solid"` (тёмная заливка) и `variant="ghost"` (без рамки), классы `.pill` и `.scope-chip`. В новом коде не использовать: проверка считает их нарушениями (D7).

## 3. Строка

```
[ лид ]  Название                    значение | Switch | ⋯ | ›
         одна подпись
```

- Делай: название в одну строку с многоточием (исключение — тексты, которые человек пишет сам: дело, напоминание, комментарий).
- Делай: не больше одной подписи. Значок состояния стоит в подписи.
- Делай: справа не больше одного значения и одного действия.
- Тап по строке — главное действие: открыть или изменить; в чек-листе — отметить, тогда изменение в «⋯».
- Не делай: кнопки и ссылки внутри `.kb-row__main`.
- Лид: флажок 28px, картинка 48px, значок 28px или ничего. Колонка лида равна его ширине: у значка 28px, а не 48px. Разделитель рисует сама строка.

## 4. Расположение

- Боковое поле — `--sheet-side` на экране, в окне и в нижней панели. Вложенные блоки второго поля не добавляют.
- Порядок в листе: сообщения → добавить → поиск → фильтры → список.
- Группы — от общего к частному.
- Одна `primary` на экран и одна на окно. Исключение: «Отчёт для врача» в «Здоровье» намеренно большая зелёная кнопка (64px, свой цвет), чтобы её замечали пожилые пользователи. Не уменьшай её и не превращай в строку.
- Всё нажимаемое не меньше 44×44. Кнопки с главным делом — 52px.
- Карточка с рамкой — только для того, что не элемент списка: ответ на замер, карточка чата.

## 5. Действия с данными

| Действие | Как |
|---|---|
| Добавить | `AddButton` → `Sheet`, или `AskField` |
| Изменить | тап по строке → `Sheet` |
| Удалить элемент списка (свайп, «⋯») | сразу; тост с «Вернуть» |
| Удалить, когда вернуть нельзя или тянется остальное | `host.showConfirm` |
| Удалить из окна | красная ссылка под главной кнопкой |

Не делай: «нажмите ещё раз для подтверждения», `window.confirm`.

## 6. Тексты

Кнопка добавления называет, что добавляет («Добавить в запасы»). Две кнопки рядом: «+» и одно слово («Блюдо», «Перекус», «Рецепт»), полное действие в `aria-label`. Текст кнопки не переносится на вторую строку. Пустое состояние: что пусто + что нажать. Ошибка: что не вышло + «Повторить». Без заголовков ЗАГЛАВНЫМИ.

## 7. Автоматическая проверка

`web/scripts/check-design.mjs`, только стандартная библиотека Node, запуск из `pnpm lint` (значит, и из `make check`). Читает CSS и TSX построчно, комментарии вырезает, для каждой строки CSS помнит текущий селектор.

Области: **F** — `src/features/**`, `src/profile/**`, `src/assistant/**`; **U** — `src/ui/**` и `styles.css`.

| Код | Где | Что отклоняет | Как ищет |
|---|---|---|---|
| D1 | F | числа в отступах | `^(padding\|margin\|gap\|row-gap\|column-gap)(-\w+)*:` и в значении есть `\d+px`, кроме `0` и `1px` |
| D2 | F, U | своё скругление | `border-radius:` не из `var(--r-*)` (можно внутри `calc` с `--sp-*`), `50%`, `0`, `inherit` |
| D3 | F, U | свой размер шрифта | `font-size:` не `var(--fs-*)` и не `inherit` |
| D4 | F | цвет не из токенов | `#hex`, `rgb(`, `hsl(` вне объявления переменной `--…` |
| D5 | F | переделка общего компонента | селектор содержит `.kb-row`, `.kb-rows`, `.kb-group`, `.cv-btn`, `.cv-add`, `.cv-input`, `.cv-segmented`, `.cv-iconbtn`, `.cv-sheet`, `.cv-empty`, `.cv-search`, `.cv-stepper`, `.kb-chips`, `.kb-chip`, `.kb-ring`, `.kb-link`, `.badge` и блок задаёт что-то кроме `grid-area`, `order`, `margin-top`, `flex` |
| D6 | F | новый вид строки | селектор с `row`, `list`, `item`, `tile` или `card` в имени класса и в блоке есть `min-height` |
| D7 | TSX вне `ui/` | старые классы и варианты | `className=…\b(card\|card-list\|page__subtitle\|page__heading\|cv-btn)\b`, `variant="(solid\|ghost)"`, `size="s"` |
| D8 | TSX вне `ui/` | кнопка без слов «добавить» | `<IconPlus` внутри `<button` без текстового соседа |

Исключения:

- строка с комментарием `/* design-ok: причина */` пропускается; причина обязательна;
- `features/food/cook.css` — отдельная тёмная палитра (D4 выключено), `HealthChart` и цвета линий графика объявляются переменными и проходят D4;
- `auth/`, `lab/`, `ui/kubi/` не проверяются.

Пока идёт переделка: `web/scripts/design-baseline.json` хранит число нарушений по паре «файл, код». Скрипт падает, если число выросло или появилась новая пара; `node scripts/check-design.mjs --update` переписывает базу только вниз. Обнулённая пара остаётся в файле, строки разделены пустой — так параллельные ветки не конфликтуют. Уменьшать базу в своей ветке не обязательно; перенесённый в другой файл CSS надо сразу переписать на токены. После шага S11 база удаляется.

Вывод: `features/craft/craft.css:84 D1 margin: 0 20px → var(--sheet-side)`.

Тест скрипта — `check-design.test.mjs`: по одному плохому и хорошему примеру на каждый код.

Что скрипт не поймает и остаётся на ревью: порядок блоков, одна главная кнопка, длина названия, способ удаления, вид на широком экране и в тёмной теме.
