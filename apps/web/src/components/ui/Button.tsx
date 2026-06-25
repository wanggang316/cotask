import { forwardRef, type ButtonHTMLAttributes } from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/cn";

const button = cva(
  "inline-flex items-center justify-center gap-1.5 rounded-[var(--radius-md)] font-medium whitespace-nowrap select-none transition-[background-color,border-color,transform,filter,box-shadow] duration-100 ease-out focus-ring disabled:opacity-50 disabled:pointer-events-none active:scale-[0.97]",
  {
    variants: {
      variant: {
        primary:
          "bg-gradient-to-b from-[var(--color-accent-hover)] to-[var(--color-accent)] text-white shadow-[var(--shadow-sm),inset_0_1px_0_0_#ffffff33] hover:brightness-110",
        warm: "bg-gradient-to-b from-[var(--color-warm-hover)] to-[var(--color-warm)] text-white shadow-[var(--shadow-sm),inset_0_1px_0_0_#ffffff33] hover:brightness-110",
        secondary:
          "bg-[var(--color-elevated)] text-[var(--color-fg)] border border-[var(--color-border)] shadow-[inset_0_1px_0_0_#ffffff0d] hover:bg-[var(--color-overlay)] hover:border-[var(--color-line-strong)]",
        ghost:
          "text-[var(--color-muted)] hover:text-[var(--color-fg)] hover:bg-[var(--color-elevated)]",
        outline:
          "border border-[var(--color-border)] text-[var(--color-fg)] hover:bg-[var(--color-elevated)] hover:border-[var(--color-line-strong)]",
        danger:
          "bg-transparent text-[var(--color-danger)] border border-[var(--color-border)] hover:bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] hover:border-[color-mix(in_srgb,var(--color-danger)_45%,transparent)]",
      },
      size: {
        sm: "h-7 px-2.5 text-xs",
        md: "h-8 px-3 text-[13px]",
        lg: "h-9 px-4 text-sm",
        icon: "h-7 w-7 p-0",
      },
    },
    defaultVariants: {
      variant: "secondary",
      size: "md",
    },
  },
);

export interface ButtonProps
  extends ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof button> {}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, ...props }, ref) => (
    <button
      ref={ref}
      className={cn(button({ variant, size }), className)}
      {...props}
    />
  ),
);
Button.displayName = "Button";
