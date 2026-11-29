import { useEffect, useRef, useState } from "react";

/** The script of Google Identity Services. */
export const GIS_SCRIPT = "https://accounts.google.com/gsi/client";

/** The part of Google Identity Services that this button uses. */
interface GoogleIdentity {
  initialize(config: {
    client_id: string;
    callback: (response: { credential?: string }) => void;
    ux_mode?: "popup" | "redirect";
    context?: "signin" | "signup" | "use";
  }): void;
  renderButton(
    parent: HTMLElement,
    options: {
      type?: "standard" | "icon";
      theme?: "outline" | "filled_blue" | "filled_black";
      size?: "large" | "medium" | "small";
      text?: "signin_with" | "signup_with" | "continue_with" | "signin";
      shape?: "rectangular" | "pill" | "circle" | "square";
      logo_alignment?: "left" | "center";
      width?: number;
    },
  ): void;
}

declare global {
  interface Window {
    google?: { accounts?: { id?: GoogleIdentity } };
  }
}

let loading: Promise<GoogleIdentity> | null = null;

/**
 * Loads the script once for the page. After a failure it removes the script,
 * so that the next call loads it again.
 */
function loadGoogleIdentity(): Promise<GoogleIdentity> {
  const ready = window.google?.accounts?.id;
  if (ready) return Promise.resolve(ready);
  loading ??= new Promise<GoogleIdentity>((resolve, reject) => {
    const script = document.createElement("script");
    const fail = (message: string) => {
      script.remove();
      loading = null;
      reject(new Error(message));
    };
    script.src = GIS_SCRIPT;
    script.async = true;
    script.onload = () => {
      const id = window.google?.accounts?.id;
      if (id) resolve(id);
      else fail("Google sign-in did not load");
    };
    script.onerror = () => fail("Could not load Google sign-in");
    document.head.appendChild(script);
  });
  return loading;
}

/**
 * "Continue with Google", rendered by Google Identity Services. It gives the
 * ID token of the account that the person picks to onCredential.
 */
export function GoogleButton({
  clientId,
  disabled = false,
  onCredential,
  onError,
}: {
  clientId: string;
  /** True while a sign-in request runs: the button takes no clicks. */
  disabled?: boolean;
  onCredential: (idToken: string) => void;
  onError: (message: string) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [failed, setFailed] = useState(false);
  // A retry after a failure loads the script again.
  const [attempt, setAttempt] = useState(0);
  // The script keeps the first callback; a ref lets it call the current one.
  const handlers = useRef({ onCredential, onError });
  handlers.current = { onCredential, onError };

  useEffect(() => {
    let cancelled = false;
    loadGoogleIdentity()
      .then((gis) => {
        const el = ref.current;
        if (cancelled || !el) return;
        gis.initialize({
          client_id: clientId,
          ux_mode: "popup",
          callback: (response) => {
            if (response.credential) handlers.current.onCredential(response.credential);
            else handlers.current.onError("Google sign-in did not return an account");
          },
        });
        const light = document.documentElement.dataset.theme === "light";
        gis.renderButton(el, {
          type: "standard",
          theme: light ? "outline" : "filled_black",
          size: "large",
          text: "continue_with",
          shape: "rectangular",
          logo_alignment: "center",
          // Google limits the width to 400 pixels.
          width: Math.min(400, Math.max(200, Math.round(el.offsetWidth))),
        });
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [clientId, attempt]);

  if (failed) {
    return (
      <p className="text-center text-[12.5px] text-[var(--color-muted)]">
        Google sign-in did not load.{" "}
        <button
          type="button"
          className="font-medium text-[var(--color-accent)] hover:underline"
          onClick={() => {
            setFailed(false);
            setAttempt((n) => n + 1);
          }}
        >
          Try again
        </button>
      </p>
    );
  }
  // The script renders the button in an iframe, so the wrapper blocks the clicks.
  return (
    <div
      ref={ref}
      data-testid="google-button"
      aria-disabled={disabled || undefined}
      className={`flex min-h-[40px] w-full justify-center transition-opacity ${disabled ? "pointer-events-none opacity-50" : ""}`}
    />
  );
}
