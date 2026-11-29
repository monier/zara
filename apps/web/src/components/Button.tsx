import type { ButtonHTMLAttributes } from "react";

interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: "primary" | "plain" | "ghost" | "danger";
  wide?: boolean;
}

const variants = {
  primary:
    "border-teal-700 bg-teal-700 font-semibold text-white hover:bg-teal-800 dark:border-teal-400 dark:bg-teal-400 dark:text-teal-950 dark:hover:bg-teal-300",
  plain:
    "border-stone-300 bg-white text-stone-900 hover:bg-stone-100 dark:border-stone-600 dark:bg-stone-900 dark:text-stone-100 dark:hover:bg-stone-800",
  danger:
    "border-red-700 bg-red-700 font-semibold text-white hover:bg-red-800 dark:border-red-400 dark:bg-red-400 dark:text-red-950 dark:hover:bg-red-300",
  ghost:
    "border-transparent bg-transparent text-stone-600 hover:bg-stone-100 hover:text-stone-900 dark:text-stone-300 dark:hover:bg-stone-800 dark:hover:text-stone-100",
};

/** A button in the app's style. */
export function Button({ variant = "plain", wide = false, className = "", ...rest }: ButtonProps) {
  return (
    <button
      className={`min-h-9 rounded-lg border px-3 py-1.5 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 disabled:cursor-not-allowed disabled:opacity-60 dark:focus-visible:outline-teal-400 ${variants[variant]} ${wide ? "w-full" : ""} ${className}`}
      {...rest}
    />
  );
}
