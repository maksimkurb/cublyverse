import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetErrorReporting } from "../../api/errorReport";
import { CardBoundary } from "./CardBoundary";
import { UnreadableResult } from "./env";

function Broken({ error }: { error: Error }): never {
  throw error;
}

const fetchMock = vi.fn();

beforeEach(() => {
  resetErrorReporting();
  fetchMock.mockReset().mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal("fetch", fetchMock);
  vi.spyOn(console, "error").mockImplementation(() => undefined);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("card boundary", () => {
  it("keeps the page, says so in place of the card and reports the error", () => {
    render(
      <>
        <CardBoundary>
          <Broken error={new TypeError("rows is undefined")} />
        </CardBoundary>
        <p>остальное на месте</p>
      </>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Не получилось показать карточку.");
    expect(screen.getByText("остальное на месте")).toBeInTheDocument();
    const reports = fetchMock.mock.calls.map(([, init]) => JSON.parse((init as RequestInit).body as string));
    expect(reports).toContainEqual(expect.objectContaining({ kind: "render", message: "TypeError: rows is undefined" }));
  });

  it("shows the fallback of an unreadable result without a report", () => {
    render(
      <CardBoundary unreadable={<span>шаг</span>}>
        <Broken error={new UnreadableResult()} />
      </CardBoundary>,
    );
    expect(screen.getByText("шаг")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    // React's development build raises the error on `window`, but no listener is installed here.
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
