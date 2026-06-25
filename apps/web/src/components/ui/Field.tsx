import {
  forwardRef,
  type InputHTMLAttributes,
  type ReactNode,
  type TextareaHTMLAttributes,
} from "react";
import { cn } from "@/lib/cn";

export function FieldLabel({ children }: { children: ReactNode }) {
  return (
    <label className="mb-1.5 block text-[11px] font-medium uppercase tracking-[0.04em] text-[var(--color-faint)]">
      {children}
    </label>
  );
}

const fieldBase =
  "w-full rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] text-[13px] text-[var(--color-fg)] placeholder:text-[var(--color-faint)] shadow-[inset_0_1px_2px_#00000033] transition-[border-color,box-shadow] duration-100 outline-none focus:border-[var(--color-accent)] focus:shadow-[inset_0_1px_2px_#00000033,0_0_0_3px_color-mix(in_srgb,var(--color-accent)_22%,transparent)]";

export const Input = forwardRef<
  HTMLInputElement,
  InputHTMLAttributes<HTMLInputElement>
>(({ className, ...props }, ref) => (
  <input
    ref={ref}
    className={cn(fieldBase, "h-8 px-2.5", className)}
    {...props}
  />
));
Input.displayName = "Input";

export const Textarea = forwardRef<
  HTMLTextAreaElement,
  TextareaHTMLAttributes<HTMLTextAreaElement>
>(({ className, ...props }, ref) => (
  <textarea
    ref={ref}
    className={cn(fieldBase, "resize-y px-2.5 py-2", className)}
    {...props}
  />
));
Textarea.displayName = "Textarea";
