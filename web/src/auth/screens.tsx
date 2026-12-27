import { useEffect, useState, type ReactNode } from "react";

import { HeroButton } from "../ui/HeroHeader";
import { Kubi, type KubiMood } from "../ui/kubi/Kubi";
import { MascotPicker } from "../ui/kubi/MascotPicker";
import { DEFAULT_MASCOT } from "../ui/kubi/mascot";
import { kubiReact } from "../ui/kubi/motion";
import type { Mascot } from "../ui/kubi/voxels";
import { rememberLoginEntry } from "./loginHistory";
import "./gate.css";

/** The full-screen frame of every page shown before the app opens. */
function Gate({
  mood,
  fill,
  title,
  children,
  action,
}: {
  mood: KubiMood;
  fill: number;
  title?: string;
  children: ReactNode;
  action?: ReactNode;
}) {
  return (
    <main className="cv-gate">
      <div className="cv-gate__head">
        <Kubi mood={mood} fill={fill} size={168} />
        <span className="cv-wordmark">cublyverse</span>
      </div>
      <div className="cv-gate__sheet">
        {title && <h1 className="cv-gate__title">{title}</h1>}
        <div className="cv-gate__text">{children}</div>
        {action && <div className="cv-gate__actions">{action}</div>}
      </div>
    </main>
  );
}

/** Asked once, before the app opens for a new user: `Me.mascot` is still null. */
export function MascotScreen({ onChoose }: { onChoose: (mascot: Mascot) => Promise<string | null> }) {
  const [mascot, setChosen] = useState<Mascot>(DEFAULT_MASCOT);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setSaving(true);
    setError(null);
    const problem = await onChoose(mascot);
    // Without a problem the app replaces this screen.
    if (problem !== null) {
      setError(problem);
      setSaving(false);
    }
  }

  return (
    <main className="cv-gate cv-gate--choice">
      <div className="cv-gate__head">
        <Kubi mascot={mascot} mood="glad" fill={1} size={150} />
      </div>
      <div className="cv-gate__sheet">
        <h1 className="cv-gate__title">Как будет выглядеть ваш Куби?</h1>
        <p className="cv-gate__text">Он живёт во всех разделах. Сменить облик можно в профиле.</p>
        <div className="cv-gate__choice">
          <MascotPicker
            value={mascot}
            disabled={saving}
            onChange={(next) => {
              setChosen(next);
              kubiReact("spin");
            }}
          />
        </div>
        {error && (
          <p className="cv-gate__error" role="alert">
            {error}
          </p>
        )}
        <div className="cv-gate__actions">
          <HeroButton loading={saving} onClick={() => void save()}>
            Готово
          </HeroButton>
        </div>
      </div>
    </main>
  );
}

/** Shown while the session is being established. */
export function SignInProgress() {
  return (
    <Gate mood="calm" fill={0.5}>
      <p role="status">Загрузка…</p>
    </Gate>
  );
}

/**
 * A plain browser without a session: the only way in is the OIDC flow below
 * `/auth/login`, which returns to the WebApp with a cookie session.
 */
export function LoginRequiredScreen() {
  // After the sign-in the browser may bring this very page back from memory.
  useEffect(() => {
    const onShow = (event: PageTransitionEvent) => {
      if (event.persisted) {
        window.location.reload();
      }
    };
    window.addEventListener("pageshow", onShow);
    return () => window.removeEventListener("pageshow", onShow);
  }, []);
  return (
    <Gate
      mood="wink"
      fill={1}
      title="Нужно войти"
      action={
        <a className="kb-btn kb-btn--primary" href="/auth/login?return_to=/app/" onClick={rememberLoginEntry}>
          Войти
        </a>
      }
    >
      <p>Войдите через SSO, чтобы открыть приложение.</p>
    </Gate>
  );
}

/** The Telegram account has no binding yet. */
export function LinkRequiredScreen({ linkUrl, onOpen }: { linkUrl: string; onOpen: (url: string) => void }) {
  return (
    <Gate
      mood="talk"
      fill={0.5}
      title="Нужно привязать аккаунт"
      action={
        <HeroButton onClick={() => onOpen(linkUrl)}>
          Привязать аккаунт
        </HeroButton>
      }
    >
      <p>
        Этот Telegram-аккаунт ещё не привязан к SSO. Привяжите его, чтобы напоминания приходили в этот чат.
      </p>
    </Gate>
  );
}

/** The session could not be established or refreshed. */
export function SessionErrorScreen({ message, onRetry }: { message: string; onRetry: () => void }) {
  return (
    <Gate
      mood="worry"
      fill={0}
      title="Не удалось открыть приложение"
      action={
        <HeroButton onClick={onRetry}>
          Повторить
        </HeroButton>
      }
    >
      <p role="alert">{message}</p>
    </Gate>
  );
}
