/** The error line of a form, announced to assistive technology as it appears. */
export function FormError({ message }: { message: string }) {
  return (
    <p role="alert" className="mb-3 min-h-5 text-sm text-red-700 dark:text-red-400">
      {message}
    </p>
  );
}
