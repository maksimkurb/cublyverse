// Signing in walks through pages of the SSO provider, and they stay in the
// history between the login screen and the app. «Back» on the first screen of
// the installed app then opened a spent sign-in page: an empty grey one. So the
// app returns to the entry the sign-in started from, and nothing of it is behind.

const KEY = "cv:login-entry";
/** Browsers keep no more entries; past that the length says nothing about the position. */
const MAX_ENTRIES = 50;

interface LoginEntry {
  login?: boolean;
}

const isLoginEntry = () => (window.history.state as LoginEntry | null)?.login === true;

/** Call right before leaving for the sign-in: remembers where the login screen is in the history. */
export function rememberLoginEntry(): void {
  try {
    const mark: LoginEntry = { login: true };
    window.history.replaceState(mark, "");
    // A new entry drops the ones ahead: now the length is the position.
    window.history.pushState(mark, "");
    window.sessionStorage.setItem(KEY, String(window.history.length));
  } catch {
    // Without the storage the sign-in works as before.
  }
}

/** After the sign-in, goes back to the login screen's entry. True when the page is about to change. */
export function leaveLoginPages(): boolean {
  try {
    const position = Number(window.sessionStorage.getItem(KEY));
    // The person came back without signing in: this is the login screen itself.
    if (!position || isLoginEntry()) {
      return false;
    }
    window.sessionStorage.removeItem(KEY);
    const { length } = window.history;
    const steps = length - position + 1;
    if (steps < 2 || length >= MAX_ENTRIES) {
      return false;
    }
    window.history.go(-steps);
    return true;
  } catch {
    return false;
  }
}
