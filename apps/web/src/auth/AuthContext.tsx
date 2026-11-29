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
  logout: () => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [initialized, setInitialized] = useState<boolean | null>(null);
  const [signup, setSignup] = useState<SignupMode | null>(null);
  const [loading, setLoading] = useState(true);

  const logout = useCallback(() => {
    clearToken();
    setUser(null);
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
        const status = await api.auth.status();
        if (cancelled) return;
        setInitialized(status.initialized);
        setSignup(status.signup ?? "allowlist");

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

  const value = useMemo<AuthContextValue>(
    () => ({ user, initialized, signup, loading, login, register, logout }),
    [user, initialized, signup, loading, login, register, logout],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used within AuthProvider");
  return ctx;
}
