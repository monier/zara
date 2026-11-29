import { strings } from "../strings";

/** The empty application shell: the product name, centred, in the system's light or dark scheme. */
export default function HomePage() {
  return (
    <main className="flex min-h-screen items-center justify-center bg-white font-sans text-slate-900 dark:bg-slate-950 dark:text-slate-100">
      <h1 className="text-5xl font-semibold tracking-tight">{strings.appName}</h1>
    </main>
  );
}
