"use client"

import * as React from "react"
import { cn } from "@/lib/utils"

function Table({ className, containerProps, stackOnMobile, ...props }: React.ComponentProps<"table"> & {
  containerProps?: React.ComponentProps<"div">
  stackOnMobile?: boolean
}) {
  const { className: containerClassName, ...containerAttributes } = containerProps ?? {}
  return (
    <div
      {...containerAttributes}
      data-slot="table-container"
      className={cn("relative w-full min-w-0 overflow-x-auto", containerClassName)}
    >
      <table
        data-slot="table"
        data-stack-on-mobile={stackOnMobile ? "" : undefined}
        role={stackOnMobile ? "table" : undefined}
        className={cn("w-full caption-bottom text-sm", className)}
        {...props}
      />
    </div>
  )
}

function TableHeader({ className, ...props }: React.ComponentProps<"thead">) {
  return (
    <thead
      data-slot="table-header"
      role="rowgroup"
      className={cn("[&_tr]:border-b", className)}
      {...props}
    />
  )
}

function TableBody({ className, ...props }: React.ComponentProps<"tbody">) {
  return (
    <tbody
      data-slot="table-body"
      role="rowgroup"
      className={cn("[&_tr:last-child]:border-0", className)}
      {...props}
    />
  )
}

function TableFooter({ className, ...props }: React.ComponentProps<"tfoot">) {
  return (
    <tfoot
      data-slot="table-footer"
      className={cn(
        "border-t bg-muted/50 font-medium [&>tr]:last:border-b-0",
        className
      )}
      {...props}
    />
  )
}

function TableRow({ className, ...props }: React.ComponentProps<"tr">) {
  return (
    <tr
      data-slot="table-row"
      role="row"
      className={cn(
        "border-b transition-colors hover:bg-muted/50 has-aria-expanded:bg-muted/50 data-[state=selected]:bg-muted",
        className
      )}
      {...props}
    />
  )
}

function TableHead({ className, ...props }: React.ComponentProps<"th">) {
  return (
    <th
      data-slot="table-head"
      role="columnheader"
      className={cn(
        "h-10 px-2 text-left align-middle font-medium whitespace-nowrap text-foreground [&:has([role=checkbox])]:pr-0 [&>[role=checkbox]]:translate-y-[2px]",
        className
      )}
      {...props}
    />
  )
}

function TableColumnResizeHandle({
  label,
  title,
  width,
  minWidth,
  maxWidth,
  onResize,
  onReset,
}: {
  label: string
  title: string
  width: number
  minWidth: number
  maxWidth: number
  onResize: (width: number) => void
  onReset: () => void
}) {
  const drag = React.useRef<{ pointerId: number; startX: number; startWidth: number } | null>(null)
  const resize = (next: number) => onResize(Math.round(Math.max(minWidth, Math.min(maxWidth, next))))

  return (
    <span
      role="separator"
      tabIndex={0}
      aria-label={label}
      aria-orientation="vertical"
      aria-valuemin={minWidth}
      aria-valuemax={maxWidth}
      aria-valuenow={Math.round(width)}
      title={title}
      className="group/resize absolute inset-y-0 right-0 flex w-3 cursor-col-resize touch-none items-center justify-center select-none outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
      onPointerDown={(event) => {
        if (!event.isPrimary || event.button !== 0) return
        event.preventDefault()
        event.currentTarget.focus({ preventScroll: true })
        drag.current = { pointerId: event.pointerId, startX: event.clientX, startWidth: width }
        event.currentTarget.setPointerCapture(event.pointerId)
      }}
      onPointerMove={(event) => {
        const current = drag.current
        if (current?.pointerId === event.pointerId) {
          resize(current.startWidth + event.clientX - current.startX)
        }
      }}
      onLostPointerCapture={() => { drag.current = null }}
      onDoubleClick={onReset}
      onKeyDown={(event) => {
        if (event.key === "Home") {
          event.preventDefault()
          onReset()
        } else if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
          event.preventDefault()
          const step = event.shiftKey ? 32 : 8
          resize(width + (event.key === "ArrowLeft" ? -step : step))
        }
      }}
    >
      <span aria-hidden="true" className="h-5 w-px bg-border group-hover/resize:bg-foreground group-focus-visible/resize:bg-foreground" />
    </span>
  )
}

function TableCell({ className, mobileLabel, mobileFullWidth, ...props }: React.ComponentProps<"td"> & {
  mobileLabel?: string
  mobileFullWidth?: boolean
}) {
  return (
    <td
      data-slot="table-cell"
      data-mobile-label={mobileLabel}
      data-mobile-full-width={mobileFullWidth ? "" : undefined}
      role="cell"
      className={cn(
        "p-2 align-middle whitespace-nowrap [&:has([role=checkbox])]:pr-0 [&>[role=checkbox]]:translate-y-[2px]",
        className
      )}
      {...props}
    />
  )
}

function TableCaption({
  className,
  ...props
}: React.ComponentProps<"caption">) {
  return (
    <caption
      data-slot="table-caption"
      className={cn("mt-4 text-sm text-muted-foreground", className)}
      {...props}
    />
  )
}

export {
  Table,
  TableHeader,
  TableBody,
  TableFooter,
  TableHead,
  TableColumnResizeHandle,
  TableRow,
  TableCell,
  TableCaption,
}
