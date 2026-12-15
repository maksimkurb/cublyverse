import { cleanup } from "@testing-library/react";

// jsdom has no scrollport; the router scrolls on navigation, so stub it.
window.scrollTo = () => undefined;
import "@testing-library/jest-dom/vitest";
import { afterEach } from "vitest";

// Vitest runs without globals, so React Testing Library cannot clean up on its
// own.
afterEach(() => {
  cleanup();
});
