// The Parachute monogram, from parachute-monogram.svg. Inline so it can take currentColor.
export function Monogram({ size = 24, color = "var(--brand)" }: { size?: number; color?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 104 104" aria-hidden style={{ color }}>
      <path
        fill="currentColor"
        fillRule="evenodd"
        d="M8 45C8 24 25 8 48 8h16c18 0 32 13 32 30S82 68 64 68H43L28 96H12l18-35L8 45Zm19-5 14 10 14-26h-7c-10 0-17 6-21 16Zm27 12h10c9 0 16-6 16-14 0-7-4-12-10-14L54 52Z"
      />
    </svg>
  );
}
