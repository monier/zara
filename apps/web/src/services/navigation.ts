// Path-based client-side routing on the History API (runner stacks/react.md → Routing): each
// screen has its own URL, Back and Forward work, and no router dependency is needed.

type Listener = () => void;
const listeners = new Set<Listener>();

window.addEventListener("popstate", () => listeners.forEach((listener) => listener()));

/** Goes to `path`; `replace` swaps the current history entry (redirects). */
export function navigate(path: string, options: { replace?: boolean } = {}): void {
  if (path === window.location.pathname) return;
  if (options.replace) window.history.replaceState(null, "", path);
  else window.history.pushState(null, "", path);
  listeners.forEach((listener) => listener());
}

/** Subscribes to path changes; returns the unsubscribe function. */
export function subscribe(listener: Listener): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}
