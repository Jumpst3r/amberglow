import { useEffect, useState } from "react";
import { hosted } from "../ext";
import { isSignInProvider, setProviderLabels, type SignInProvider } from "../lib/signIn";

/** Who may create an account on a multi-user install (see backend package
 *  signup). */
type SignupMode = "approval" | "invite" | "open";

interface SignInInfo {
  methods: string[] | null;
  signup: SignupMode;
}

let cached: Promise<SignInInfo> | null = null;

/** What /api/auth/providers says: the sign-in methods (null when it could not
 *  be asked) and the signup mode. Adopts the providers' button names. */
function loadInfo(): Promise<SignInInfo> {
  cached ??= fetch("/api/auth/providers", { credentials: "same-origin" })
    .then((r) => (r.ok ? r.json() : null))
    .then((data) => {
      setProviderLabels(data?.labels);
      const signup: SignupMode = data?.signup === "invite" || data?.signup === "open" ? data.signup : "approval";
      return { methods: Array.isArray(data?.providers) ? (data.providers as string[]) : null, signup };
    })
    .catch(() => {
      cached = null; // try again on the next mount
      return { methods: null, signup: "approval" as const };
    });
  return cached;
}

function loadMethods(): Promise<string[] | null> {
  return loadInfo().then((i) => i.methods);
}

/** The install's signup mode, or null while it is being asked. */
export function useSignupMode(): SignupMode | null {
  const [mode, setMode] = useState<SignupMode | null>(null);
  useEffect(() => {
    let live = true;
    loadInfo().then((i) => live && setMode(i.signup));
    return () => {
      live = false;
    };
  }, []);
  return mode;
}

function loadProviders(): Promise<SignInProvider[]> {
  return loadMethods().then((methods) => {
    const list = (methods ?? []).filter(isSignInProvider);
    return list.length ? list : (hosted.signInFallback ?? []);
  });
}

/** How this deployment signs people in: with the single user's password, or
 *  through OAuth providers. Null while it is being asked. */
export function useSignInMode(): "password" | "oauth" | null {
  const [mode, setMode] = useState<"password" | "oauth" | null>(null);
  useEffect(() => {
    let live = true;
    loadMethods().then((m) => live && setMode(m?.includes("password") ? "password" : "oauth"));
    return () => {
      live = false;
    };
  }, []);
  return mode;
}

/** The sign-in providers this deployment has configured, or null while
 *  loading. Falls back to the deployment's signInFallback when the server cannot be asked. */
export function useSignInProviders(enabled = true): SignInProvider[] | null {
  const [providers, setProviders] = useState<SignInProvider[] | null>(null);
  useEffect(() => {
    if (!enabled) return;
    let live = true;
    loadProviders().then((p) => live && setProviders(p));
    return () => {
      live = false;
    };
  }, [enabled]);
  return providers;
}
