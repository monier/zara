import type { InputHTMLAttributes } from "react";

interface TextFieldProps extends InputHTMLAttributes<HTMLInputElement> {
  id: string;
  label: string;
}

/** A labelled input in the app's style. */
export function TextField({ id, label, ...input }: TextFieldProps) {
  return (
    <div className="mb-3 grid gap-1">
      <label
        htmlFor={id}
        className="text-xs font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-300"
      >
        {label}
      </label>
      <input
        id={id}
        className="min-h-10 w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-stone-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 dark:border-stone-600 dark:bg-stone-900 dark:text-stone-100 dark:focus-visible:outline-teal-400"
        {...input}
      />
    </div>
  );
}
