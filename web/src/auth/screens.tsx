import type { ReactNode } from "react";

import { HeroButton } from "../ui/HeroHeader";
import { Kubi, type KubiMood } from "../ui/kubi/Kubi";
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
  return (
    <Gate
      mood="wink"
      fill={1}
      title="Нужно войти"
      action={
        <a className="kb-btn kb-btn--primary" href="/auth/login?return_to=/app/">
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
