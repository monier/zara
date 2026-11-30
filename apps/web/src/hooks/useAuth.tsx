import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import * as account from "../services/account";
import type { Account } from "../services/api/auth";
import { setSessionEndedHandler } from "../services/api/client";

export type AuthState =
  | { status: "loading" }
  | { status: "signedOut"; notice?: string }
  /** `locked`: a single sign-on account whose key is not in this browser yet (passphrase screen). */
  | { status: "signedIn"; account: Account; locked: boolean };

export interface AuthContextValue {
  state: AuthState;
  register: (email: string, password: string) => Promise<void>;
  signIn: (email: string, password: string) => Promise<void>;
  signOut: () => Promise<void>;
  changePassword: (current: string, next: string) => Promise<void>;
  /** A single sign-on account's first encryption passphrase. */
  setPassphrase: (passphrase: string) => Promise<void>;
  /** Unlocks a single sign-on account on this browser; throws WrongPassphraseError locally. */
  unlock: (passphrase: string) => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

/**
 * Holds who is signed in. On start it asks the server (fresh permissions, never a stale snapshot)
 * and checks the account key is still in this browser; when the server reports the session ended
 * it forgets the keys and signs out.
 */
export function AuthProvider({
  children,
  lockedNotice,
}: {
  children: ReactNode;
  lockedNotice: string;
}) {
  const [state, setState] = useState<AuthState>({ status: "loading" });

  useEffect(() => {
    let active = true;
    setSessionEndedHandler(() => {
      void account.forgetKeys();
      setState({ status: "signedOut" });
    });
    account
      .restoreSession()
      .then((restored) => {
        if (!active) return;
        if (restored.kind === "signedIn")
          setState({ status: "signedIn", account: restored.account, locked: restored.locked });
        else if (restored.kind === "locked")
          setState({ status: "signedOut", notice: lockedNotice });
        else setState({ status: "signedOut" });
      })
      .catch(() => {
        if (active) setState({ status: "signedOut" });
      });
    return () => {
      active = false;
      setSessionEndedHandler(null);
    };
  }, [lockedNotice]);

  const register = useCallback(async (email: string, password: string) => {
    const created = await account.registerAccount(email, password);
    setState({ status: "signedIn", account: created, locked: false });
  }, []);

  const signIn = useCallback(async (email: string, password: string) => {
    const signedIn = await account.signIn(email, password);
    setState({ status: "signedIn", account: signedIn, locked: false });
  }, []);

  const signOut = useCallback(async () => {
    try {
      await account.signOut();
    } finally {
      setState({ status: "signedOut" });
    }
  }, []);

  const changePassword = useCallback(
    async (current: string, next: string) => {
      if (state.status !== "signedIn") return;
      const updated = await account.changePassword(state.account, current, next);
      setState({ status: "signedIn", account: updated, locked: false });
    },
    [state],
  );

  const setPassphrase = useCallback(async (passphrase: string) => {
    const updated = await account.setPassphrase(passphrase);
    setState({ status: "signedIn", account: updated, locked: false });
  }, []);

  const unlock = useCallback(
    async (passphrase: string) => {
      if (state.status !== "signedIn") return;
      await account.unlockWithPassphrase(state.account, passphrase);
      setState({ status: "signedIn", account: state.account, locked: false });
    },
    [state],
  );

  const value = useMemo(
    () => ({ state, register, signIn, signOut, changePassword, setPassphrase, unlock }),
    [state, register, signIn, signOut, changePassword, setPassphrase, unlock],
  );
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

/** The auth context; fails loudly outside its provider. */
export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext);
  if (!value) throw new Error("useAuth must be used inside <AuthProvider>");
  return value;
}
