import { useEffect, useState, type ReactElement, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "./components/ui/alert-dialog.tsx";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "./components/ui/collapsible.tsx";

export function Disclosure({
  title,
  children,
  defaultOpen = false,
  open,
  className,
  contentClassName,
  compact = false,
}: {
  title: ReactNode;
  children: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  className?: string;
  contentClassName?: string;
  compact?: boolean;
}) {
  const [expanded, setExpanded] = useState(open ?? defaultOpen);
  useEffect(() => {
    if (open !== undefined) setExpanded(open);
  }, [open]);
  return (
    <Collapsible
      open={expanded}
      onOpenChange={setExpanded}
      className={cn("rounded-lg border bg-card text-card-foreground", className)}
    >
      <CollapsibleTrigger
        className={cn(
          "flex w-full items-center gap-2 rounded-lg px-4 py-3 text-left font-medium outline-none transition-colors hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50",
          compact ? "min-h-8 text-xs" : "min-h-11 text-sm",
        )}
      >
        <ChevronRight
          className={cn(
            "size-4 shrink-0 text-muted-foreground transition-transform",
            expanded && "rotate-90",
          )}
          aria-hidden="true"
        />
        <span className="min-w-0 flex-1">{title}</span>
      </CollapsibleTrigger>
      <CollapsibleContent
        forceMount
        className={cn("px-4 pb-4 data-[state=closed]:hidden", contentClassName)}
      >
        {children}
      </CollapsibleContent>
    </Collapsible>
  );
}

export function ConfirmAction({
  trigger,
  title,
  description,
  confirmLabel,
  pendingLabel,
  busy = false,
  destructive = true,
  onConfirm,
}: {
  trigger: ReactElement;
  title: string;
  description: ReactNode;
  confirmLabel: string;
  pendingLabel?: string;
  busy?: boolean;
  destructive?: boolean;
  onConfirm: () => void;
}) {
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>{trigger}</AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
          <AlertDialogAction
            variant={destructive ? "destructive" : "default"}
            disabled={busy}
            onClick={onConfirm}
          >
            {busy ? (pendingLabel ?? "Working…") : confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
