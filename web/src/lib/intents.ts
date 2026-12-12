import { useLocation, useNavigate } from "@tanstack/react-router";
import { useEffect, useRef } from "react";

export type Intent = "add-member" | "create-team" | "create-api-key";

declare module "@tanstack/history" {
  interface HistoryState {
    intent?: Intent;
    takeover?: { param: string; id: string };
  }
}

// A blocked navigation never commits its intent. Consume the action once so
// revisiting this history entry cannot reopen a dismissed dialog.
export function useIntent(intent: Intent, handler: () => void) {
  const navigate = useNavigate();
  const requested = useLocation({ select: (location) => location.state.intent });
  const consuming = useRef(false);
  const ref = useRef(handler);
  ref.current = handler;
  useEffect(() => {
    if (requested !== intent) {
      consuming.current = false;
      return;
    }
    if (consuming.current) return;
    consuming.current = true;
    void navigate({
      to: ".",
      replace: true,
      search: true,
      hash: true,
      resetScroll: false,
      state: ({ intent: _consumed, ...rest }) => rest,
    });
    ref.current();
  }, [intent, requested, navigate]);
}
