import { useEffect, useRef, useState } from "react";

/** True while the browser reports a network connection. */
export function useOnline(): boolean {
  const [online, setOnline] = useState(() => (typeof navigator === "undefined" ? true : navigator.onLine));
  useEffect(() => {
    const down = () => setOnline(false);
    const up = () => setOnline(true);
    window.addEventListener("offline", down);
    window.addEventListener("online", up);
    return () => {
      window.removeEventListener("offline", down);
      window.removeEventListener("online", up);
    };
  }, []);
  return online;
}

/** Runs `flush` on every live-stream resync (a fresh snapshot replaced the cache). */
export function useStreamResync(flush: () => void): void {
  const flushRef = useRef(flush);
  flushRef.current = flush;
  useEffect(() => {
    const resync = () => flushRef.current();
    window.addEventListener("food:stream-resync", resync);
    return () => window.removeEventListener("food:stream-resync", resync);
  }, []);
}
