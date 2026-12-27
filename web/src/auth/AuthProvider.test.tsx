import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { resetSessionState } from "./session";
import { AuthProvider, type AuthDeps } from "./AuthProvider";
import type { Me } from "../api/client";
import { makeFakeHost } from "../test/fakeHost";
import { renderWithHost } from "../test/render";

const user: Me = {
  id: "user-1",
  email: "user@example.com",
  display_name: "Иван",
  delivery_mode: "telegram_then_matrix",
  disabled_modules: [],
  mascot: "cat",
  created_at: "2026-01-15T09:30:00Z",
  bindings: [],
};

function deps(overrides: Partial<AuthDeps> = {}): AuthDeps {
  return {
    loadMe: vi.fn(async () => ({ kind: "ok" as const, user })),
    signInTelegram: vi.fn(async () => ({ status: "ok" as const, token: "token-1", user })),
    chooseMascot: vi.fn(async (mascot) => ({ kind: "ok" as const, user: { ...user, mascot } })),
    logout: vi.fn(async () => {}),
    ...overrides,
  };
}

function renderAuth(host = makeFakeHost(), authDeps = deps()) {
  renderWithHost(
    <AuthProvider deps={authDeps}>
      <p>Готово</p>
    </AuthProvider>,
    host,
  );
  return { host, authDeps };
}

beforeEach(() => {
  resetSessionState();
});

describe("AuthProvider", () => {
  it("shows the sign-in screen when the browser has no session", async () => {
    const { authDeps } = renderAuth(
      makeFakeHost(),
      deps({ loadMe: vi.fn(async () => ({ kind: "unauthorized" as const })) }),
    );

    expect(await screen.findByText("Нужно войти")).toBeInTheDocument();
    const link = screen.getByRole("link", { name: "Войти" });
    expect(link).toHaveAttribute("href", "/auth/login?return_to=/app/");
    expect(authDeps.loadMe).toHaveBeenCalledTimes(1);
  });

  it("asks a new user what Kubi looks like, once, and then opens the app", async () => {
    const { authDeps } = renderAuth(makeFakeHost(), deps({ loadMe: vi.fn(async () => ({ kind: "ok" as const, user: { ...user, mascot: null } })) }));
    expect(await screen.findByText("Как будет выглядеть ваш Куби?")).toBeInTheDocument();
    expect(screen.queryByText("Готово", { selector: "p" })).toBeNull();
    expect(screen.getByRole("radio", { name: "Котик" })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: "Лягушка" }));
    fireEvent.click(screen.getByRole("button", { name: "Готово" }));
    expect(await screen.findByText("Готово", { selector: "p" })).toBeInTheDocument();
    expect(authDeps.chooseMascot).toHaveBeenCalledWith("frog");
  });

  it("keeps the choice open when it could not be saved", async () => {
    renderAuth(
      makeFakeHost(),
      deps({
        loadMe: vi.fn(async () => ({ kind: "ok" as const, user: { ...user, mascot: null } })),
        chooseMascot: vi.fn(async () => ({ kind: "error" as const, message: "Нет связи" })),
      }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Готово" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Нет связи");
    expect(screen.getByRole("button", { name: "Готово" })).toBeEnabled();
  });

  it("renders the app after a successful browser session", async () => {
    renderAuth();
    expect(await screen.findByText("Готово")).toBeInTheDocument();
  });

  it("shows the binding screen for an unlinked Telegram account", async () => {
    const host = makeFakeHost({ kind: "telegram", isTelegram: true, initData: "hash=1" });
    const { authDeps } = renderAuth(
      host,
      deps({
        signInTelegram: vi.fn(async () => ({ status: "link_required" as const, link_url: "/auth/login?state=1" })),
      }),
    );

    expect(await screen.findByText("Нужно привязать аккаунт")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Привязать аккаунт" }));
    expect(host.openLink).toHaveBeenCalledWith("/auth/login?state=1");
    expect(authDeps.loadMe).not.toHaveBeenCalled();
  });

  it("renders the app after a successful Telegram sign-in", async () => {
    const host = makeFakeHost({ kind: "telegram", isTelegram: true, initData: "hash=1" });
    const { authDeps } = renderAuth(host);

    expect(await screen.findByText("Готово")).toBeInTheDocument();
    expect(authDeps.signInTelegram).toHaveBeenCalledWith("hash=1");
    expect(authDeps.loadMe).toHaveBeenCalledTimes(1);
  });

  it("explains a backend failure", async () => {
    renderAuth(
      makeFakeHost(),
      deps({ loadMe: vi.fn(async () => ({ kind: "error" as const, message: "База недоступна" })) }),
    );

    expect(await screen.findByText("База недоступна")).toBeInTheDocument();
  });
});
