import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { HeroHeader } from "./HeroHeader";
import { Kubi } from "./kubi/Kubi";

describe("HeroHeader", () => {
  it("renders the strip titles, the hero and the sheet content", () => {
    render(
      <HeroHeader
        title="Напоминания"
        shortTitle="Таблетка"
        heroTitle="Выпить таблетку"
        heroText="Ждёт отметки с 09:30"
        visual={<Kubi mood="wait" fill={0} app="reminders" label="Куби ждёт" />}
      >
        <p>строки</p>
      </HeroHeader>,
    );
    expect(screen.getByRole("heading", { level: 1, name: "Напоминания" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "Выпить таблетку" })).toBeInTheDocument();
    expect(screen.getByText("Ждёт отметки с 09:30")).toBeInTheDocument();
    expect(screen.getByText("строки")).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Куби ждёт" })).toBeInTheDocument();
  });

  it("puts a full-width photo under the strip buttons instead of the round visual", () => {
    const { container } = render(
      <HeroHeader title="Рецепт" heroTitle="Борщ" cover={0.75} visual={<img src="/a.jpg" alt="Борщ" />} back={<button type="button">Назад</button>}>
        <p>строки</p>
      </HeroHeader>,
    );
    expect(container.querySelector(".kb-hero-wrap")).toHaveClass("kb-hero-wrap--cover", "kb-hero-wrap--overlay");
    expect(container.querySelector(".kb-strip")).toContainElement(screen.getByRole("img", { name: "Борщ" }));
    expect(container.querySelector(".kb-hero__slot")).toBeNull();
  });

  it("keeps the photo below what stands above the headline", () => {
    const { container } = render(
      <HeroHeader title="Неделя" heroTitle="Борщ" cover={0.5} heroTop={<p>дни</p>} aside={<span>Куби</span>} visual={<img src="/a.jpg" alt="" />}>
        <p>строки</p>
      </HeroHeader>,
    );
    expect(container.querySelector(".kb-hero-wrap")).not.toHaveClass("kb-hero-wrap--overlay");
    expect(screen.getByText("Куби")).toBeInTheDocument();
  });

  it("shows a folding photo without a headline row", () => {
    const { container } = render(
      <HeroHeader title="Неделя" cover={0.6} fold heroTop={<p>дни</p>} visual={<img src="/a.jpg" alt="Борщ" />}>
        <p>строки</p>
      </HeroHeader>,
    );
    expect(container.querySelector(".kb-hero-wrap")).toHaveClass("kb-hero-wrap--fold", "kb-hero-wrap--bare");
    expect(container.querySelector(".kb-hero__row")).toBeNull();
  });

  it("pins the row below the strip and lets the strip and the row above it go", () => {
    const { container } = render(
      <HeroHeader title="Неделя" cover={0.6} fold above={<p>вкладки</p>} pinned={<p>дни</p>} visual={<img src="/a.jpg" alt="Борщ" />}>
        <p>строки</p>
      </HeroHeader>,
    );
    const wrap = container.querySelector(".kb-hero-wrap");
    expect(wrap).toHaveClass("kb-hero-wrap--above", "kb-hero-wrap--pinned");
    expect(wrap).not.toHaveClass("kb-hero-wrap--overlay");
    const order = [...(wrap?.children ?? [])].map((element) => element.className.split(" ")[0]);
    expect(order).toEqual(["kb-under", "kb-cap", "kb-above", "kb-strip", "kb-pin", "kb-hero", "kb-sheet"]);
  });

  it("leaves Kubi in the hero when there is no strip to travel to", () => {
    const { container } = render(
      <HeroHeader title="Неделя" heroTitle="Пусто" pinned={<p>дни</p>} visual={<Kubi mood="calm" fill={0} app="food" label="Куби" />}>
        <p>строки</p>
      </HeroHeader>,
    );
    expect(container.querySelector(".kb-fly")).toBeNull();
    expect(container.querySelector(".kb-hero__slot")).toContainElement(screen.getByRole("img", { name: "Куби" }));
  });

  it("puts a folding photo under the sheet unless something stands below it", () => {
    const head = (actions?: string) => (
      <HeroHeader title="Неделя" cover={0.6} fold actions={actions} visual={<img src="/a.jpg" alt="Борщ" />}>
        <p>строки</p>
      </HeroHeader>
    );
    const { container, rerender } = render(head());
    expect(container.querySelector(".kb-under .kb-fly")).not.toBeNull();
    expect(container.querySelector(".kb-strip .kb-fly")).toBeNull();
    rerender(head("Собрать неделю"));
    expect(container.querySelector(".kb-under")).toBeNull();
    expect(container.querySelector(".kb-strip .kb-fly")).not.toBeNull();
  });
});
