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
});
