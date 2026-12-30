import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { Badge, Button, Chips, SearchField, Sheet, Stepper } from "./controls";

describe("Button", () => {
  it("has one scale: big for the main action", () => {
    render(
      <>
        <Button>Отмена</Button>
        <Button variant="primary" big>
          Сохранить
        </Button>
      </>,
    );
    expect(screen.getByRole("button", { name: "Отмена" })).not.toHaveClass("cv-btn--big");
    expect(screen.getByRole("button", { name: "Сохранить" })).toHaveClass("cv-btn--primary", "cv-btn--big");
  });
});

describe("SearchField", () => {
  function Search() {
    const [value, setValue] = useState("");
    return <SearchField label="Поиск в каталоге" value={value} onChange={setValue} />;
  }

  it("is named, offers to clear only what was typed and keeps the focus", () => {
    render(<Search />);
    const field = screen.getByRole("searchbox", { name: "Поиск в каталоге" });
    expect(screen.queryByRole("button", { name: "Очистить поиск" })).not.toBeInTheDocument();
    fireEvent.change(field, { target: { value: "гречка" } });
    fireEvent.click(screen.getByRole("button", { name: "Очистить поиск" }));
    expect(field).toHaveValue("");
    expect(field).toHaveFocus();
  });
});

describe("Chips", () => {
  const DAYS = [
    { value: 1, label: "Пн", ariaLabel: "Понедельник" },
    { value: 2, label: "Вт", ariaLabel: "Вторник" },
  ];

  it("marks the one chosen", () => {
    const onChange = vi.fn();
    render(<Chips label="День" options={DAYS} value={2} onChange={onChange} />);
    expect(screen.getByRole("button", { name: "Вторник" })).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(screen.getByRole("button", { name: "Понедельник" }));
    expect(onChange).toHaveBeenCalledWith(1);
  });

  it("toggles many and keeps the order of the options", () => {
    const onChange = vi.fn();
    render(<Chips label="Дни" multiple options={DAYS} value={[2]} onChange={onChange} />);
    fireEvent.click(screen.getByRole("button", { name: "Понедельник" }));
    expect(onChange).toHaveBeenLastCalledWith([1, 2]);
    fireEvent.click(screen.getByRole("button", { name: "Вторник" }));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });

  it("shows no pressed state for plain quick picks", () => {
    render(<Chips label="Быстро" options={[{ value: "+5", label: "+5" }]} onChange={() => undefined} />);
    expect(screen.getByRole("button", { name: "+5" })).not.toHaveAttribute("aria-pressed");
  });
});

describe("Stepper", () => {
  it("steps both ways and takes typed values", () => {
    const onStep = vi.fn();
    const onChange = vi.fn();
    render(<Stepper label="Количество" value="2" onStep={onStep} onChange={onChange} />);
    fireEvent.click(screen.getByRole("button", { name: "Меньше: Количество" }));
    fireEvent.click(screen.getByRole("button", { name: "Больше: Количество" }));
    expect(onStep.mock.calls).toEqual([[-1], [1]]);
    fireEvent.change(screen.getByRole("textbox", { name: "Количество" }), { target: { value: "5" } });
    expect(onChange).toHaveBeenCalledWith("5");
  });

  it("only shows the value without onChange and stops at a bound", () => {
    render(<Stepper label="Порций" value="1 порция" onStep={() => undefined} decrementDisabled />);
    expect(screen.getByRole("status", { name: "Порций" })).toHaveTextContent("1 порция");
    expect(screen.getByRole("button", { name: "Меньше: Порций" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Больше: Порций" })).toBeEnabled();
  });
});

describe("Badge", () => {
  it("adds a tone only when it has one", () => {
    render(
      <>
        <Badge>Частная</Badge>
        <Badge tone="warn">скоро</Badge>
      </>,
    );
    expect(screen.getByText("Частная")).toHaveAttribute("class", "badge");
    expect(screen.getByText("скоро")).toHaveClass("badge", "badge--warn");
  });
});

describe("Sheet footer", () => {
  it("keeps the main button and the delete link outside the scrolling body", () => {
    const onSubmit = vi.fn((event: { preventDefault: () => void }) => event.preventDefault());
    const onDelete = vi.fn();
    render(
      <Sheet
        title="Изменить"
        onClose={() => undefined}
        footer={
          <Button type="submit" form="edit" variant="primary" big block>
            Сохранить
          </Button>
        }
        deleteAction={{ label: "Удалить позицию", onClick: onDelete }}
      >
        <form id="edit" onSubmit={onSubmit} />
      </Sheet>,
    );
    const save = screen.getByRole("button", { name: "Сохранить" });
    expect(save.closest(".cv-sheet__body")).toBeNull();
    fireEvent.click(save);
    expect(onSubmit).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Удалить позицию" }));
    expect(onDelete).toHaveBeenCalledTimes(1);
  });

  it("has no footer unless asked", () => {
    render(
      <Sheet title="О нормах" onClose={() => undefined}>
        Текст
      </Sheet>,
    );
    expect(document.querySelector(".cv-sheet__foot")).toBeNull();
  });
});
