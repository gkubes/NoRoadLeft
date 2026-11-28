const sessionKey = "noroadleft.session";

export function readSessionToken(): string | null {
  try {
    return sessionStorage.getItem(sessionKey);
  } catch {
    return null;
  }
}

export function rememberSessionToken(token: string): void {
  try {
    sessionStorage.setItem(sessionKey, token);
  } catch {
    // Keep the signed-in session in memory if storage is unavailable.
  }
}

export function forgetSessionToken(expected?: string): void {
  try {
    if (expected === undefined || sessionStorage.getItem(sessionKey) === expected) {
      sessionStorage.removeItem(sessionKey);
    }
  } catch {
    // Storage may be disabled.
  }
}
