// The two state icons of the chat cards that the app's icon set lacks.

import type { SVGProps } from "react";

type IconProps = SVGProps<SVGSVGElement> & { size?: number };

function Glyph({ size = 20, children, ...rest }: IconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      {...rest}
    >
      {children}
    </svg>
  );
}

/** A question waiting for an answer. */
export function IconQuestion(props: IconProps) {
  return (
    <Glyph {...props}>
      <path d="M8.8 9a3.2 3.2 0 0 1 6.4 0c0 2.4-3.2 2.6-3.2 5" />
      <path d="M12 18.2h.01" />
    </Glyph>
  );
}

/** Something was put back. */
export function IconUndo(props: IconProps) {
  return (
    <Glyph {...props}>
      <path d="M9 5 5 9l4 4" />
      <path d="M5 9h9a5 5 0 0 1 0 10h-3" />
    </Glyph>
  );
}
