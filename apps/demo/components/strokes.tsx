// The character 玉 from the project's icon (favicon.svg), as the five strokes
// in which it is written. A run has five steps, and each step writes one.
const shapes = [
  { className: "ink", d: "M12 8h40v8H12z", number: [8, 12] },
  { className: "jade", d: "M28 16h8v32h-8z", number: [32, 22] },
  { className: "red", d: "M16 28h32v8H16z", number: [12, 32] },
  { className: "gold", d: "M8 48h48v8H8z", number: [4, 52] },
  { className: "dot", d: "M41 42a4 4 0 1 0 8 0a4 4 0 1 0-8 0z", number: [53, 42] },
] as const

interface Props {
  /** For each stroke: whether it is written. */
  written: readonly boolean[]
  /** The stroke that is being written now. */
  current?: number
  numbered?: boolean
  label?: string
}

export function Strokes({ written, current, numbered, label }: Props) {
  return (
    <svg className="strokes" viewBox="0 0 64 64" role={label ? "img" : undefined} aria-label={label} aria-hidden={label ? undefined : true}>
      <path className="guide" d="M32 0v64M0 32h64" />
      {shapes.map(({ className, d }, i) => (
        <path key={d} d={d} className={`stroke ${className} ${written[i] ? "written" : i === current ? "current" : "open"}`} />
      ))}
      {numbered &&
        shapes.map(({ d, number: [x, y] }, i) => (
          <g key={d} className={i === 1 ? "number light" : "number"}>
            <text x={x} y={y}>
              {i + 1}
            </text>
          </g>
        ))}
    </svg>
  )
}
