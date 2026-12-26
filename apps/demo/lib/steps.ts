import { arrived, recorded, type Run } from "./run.ts"
import { scenarios } from "./scenarios.ts"

export type StepName = "draft" | "issue" | "void" | "files" | "webhook" | "log"
export interface Step {
  name: StepName
  done: boolean
}

/** The five steps of a run, one for each stroke. A run with a void has its log in the webhook step. */
export function stepsOf(run: Run): Step[] {
  const issued = run.invoice.status !== "draft"
  const voids = scenarios[run.scenario].voidReason !== undefined
  // A run that still has to be voided gets more files and events.
  const settled = issued && (!voids || run.creditNote !== null)
  const files = settled && run.files.every((f) => f.status === "ready")
  const steps: Step[] = [
    { name: "draft", done: true },
    { name: "issue", done: issued },
  ]
  if (voids) {
    return [...steps, { name: "void", done: settled }, { name: "files", done: files }, { name: "webhook", done: settled && run.events.every(recorded) }]
  }
  return [...steps, { name: "files", done: files }, { name: "webhook", done: settled && run.events.every(arrived) }, { name: "log", done: settled && run.events.every(recorded) }]
}
