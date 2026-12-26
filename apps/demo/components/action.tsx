import type { ReactNode } from "react"

interface Props {
  busy: boolean
  onClick: () => void
  /** The button that puts the seal on the invoice. */
  seal?: boolean
  describedBy?: string
  children: ReactNode
}

/** A button that does nothing while it is busy, but keeps the keyboard's focus, which a disabled one loses. */
export function Action({ busy, onClick, seal, describedBy, children }: Props) {
  return (
    <button type="button" className={seal ? "button seal-red" : "button"} aria-disabled={busy} aria-describedby={describedBy} onClick={busy ? undefined : onClick}>
      {children}
    </button>
  )
}
