import { AppHeader } from "../components/AppHeader";
import { Button } from "../components/Button";
import { strings } from "../strings";

interface PendingPageProps {
  email: string;
  onBack: () => void;
}

/** "Waiting for approval" (mockup tab "Pending"): after registering, and when a pending user signs in. */
export default function PendingPage({ email, onBack }: PendingPageProps) {
  return (
    <>
      <AppHeader />
      <main className="mx-auto max-w-sm px-5 pt-16 pb-16 text-center">
        <h1 className="text-xl font-semibold tracking-tight">{strings.pending.title}</h1>
        <p className="my-4 text-sm text-stone-600 dark:text-stone-300">
          {strings.pending.body(email)}
        </p>
        <Button onClick={onBack}>{strings.pending.back}</Button>
      </main>
    </>
  );
}
