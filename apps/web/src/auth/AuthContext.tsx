import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import type { SignupMode, User } from "@cotask/core";
import { api, setUnauthorizedHandler } from "@/lib/api";
import { clearToken, getToken, setToken } from "@/lib/token";

interface AuthContextValue {
  user: User | null;
  initialized: boolean | null;
  /** Who can sign up without a join link; null when the server is not reachable. */
  signup: SignupMode | null;
  loading: boolean;
  login: (email: string, password: string) => Promise<void>;
  /** A valid joinCode signs up when the policy does not, and joins its team. */
  register: (email: string, password: string, name: string, joinCode?: string) => Promise<void>;
  /** The web client ID of Google sign-in; null when the server has it off. */
  googleClientId: string | null;
  /** Signs in or signs up with a Google ID token, as register for a joinCode. */
  loginWithGoogle: (idToken: string, joinCode?: string) => Promise<void>;
  /** True after a Google sign-in that removed the password of the account. */
  passwordRemoved: boolean;
  dismissPasswordRemoved: () => void;
  logout: () => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [initialized, setInitialized] = useState<boolean | null>(null);
  const [signup, setSignup] = useState<SignupMode | null>(null);
  const [googleClientId, setGoogleClientId] = useState<string | null>(null);
  const [passwordRemoved, setPasswordRemoved] = useState(false);
  const [loading, setLoading] = useState(true);

  const logout = useCallback(() => {
    clearToken();
    setUser(null);
    setPasswordRemoved(false);
  }, []);

  // Wire the global 401 handler to clear local user state.
  useEffect(() => {
    setUnauthorizedHandler(() => setUser(null));
    return () => setUnauthorizedHandler(null);
  }, []);

  useEffect(() => {
    let cancelled = false;
    async function boot() {
      try {
        // Google sign-in is optional: a failure only hides its button.
        const [status, google] = await Promise.all([
          api.auth.status(),
          api.auth.googleConfig().catch(() => null),
        ]);
        if (cancelled) return;
        setInitialized(status.initialized);
        setSignup(status.signup ?? "allowlist");
        setGoogleClientId(google?.clientId || null);

        const token = getToken();
        if (token) {
          try {
            const me = await api.auth.me();
            if (!cancelled) setUser(me);
          } catch {
            if (!cancelled) {
              clearToken();
              setUser(null);
            }
          }
        }
      } catch {
        // Backend unreachable: leave initialized null; UI shows a hint.
        if (!cancelled) setInitialized(null);
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    void boot();
    return () => {
      cancelled = true;
    };
  }, []);

  const login = useCallback(async (email: string, password: string) => {
    const res = await api.auth.login({ email, password });
    setToken(res.token);
    setUser(res.user);
    setInitialized(true);
  }, []);

  const register = useCallback(
    async (email: string, password: string, name: string, joinCode?: string) => {
      const res = await api.auth.register({ email, password, name, joinCode });
      setToken(res.token);
      setUser(res.user);
      setInitialized(true);
    },
    [],
  );

  const loginWithGoogle = useCallback(async (idToken: string, joinCode?: string) => {
    const res = await api.auth.google({ idToken, joinCode });
    setToken(res.token);
    setUser(res.user);
    setInitialized(true);
    setPasswordRemoved(!!res.passwordRemoved);
  }, []);

  const dismissPasswordRemoved = useCallback(() => setPasswordRemoved(false), []);

  const value = useMemo<AuthContextValue>(
    () => ({
      user,
      initialized,
      signup,
      loading,
      login,
      register,
      googleClientId,
      loginWithGoogle,
      passwordRemoved,
      dismissPasswordRemoved,
      logout,
    }),
    [
      user,
      initialized,
      signup,
      loading,
      login,
      register,
      googleClientId,
      loginWithGoogle,
      passwordRemoved,
      dismissPasswordRemoved,
      logout,
    ],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used within AuthProvider");
  return ctx;
}
