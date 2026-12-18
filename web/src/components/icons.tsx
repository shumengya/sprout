import type { ReactNode } from "react";

// 界面用到的几个线条图标，自己画的，跟随文字颜色。
function Svg({ size = 16, children }: { size?: number; children: ReactNode }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {children}
    </svg>
  );
}

interface IconProps {
  size?: number;
}

export function IconSprout({ size }: IconProps) {
  return (
    <Svg size={size}>
      <path d="M12 21v-8" />
      <path d="M12 13c0-4-3-6-7-6 0 4 3 6 7 6z" fill="currentColor" fillOpacity="0.18" />
      <path d="M12 11c0-4 3-7 7-7 0 4-3 7-7 7z" fill="currentColor" fillOpacity="0.18" />
    </Svg>
  );
}

export function IconCopy({ size }: IconProps) {
  return <Svg size={size}><rect x="8" y="8" width="12" height="13" rx="2" /><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v10a1 1 0 0 0 1 1h1" /></Svg>;
}

export function IconPlus({ size }: IconProps) {
  return (
    <Svg size={size}>
      <path d="M12 5v14M5 12h14" />
    </Svg>
  );
}

export function IconClose({ size }: IconProps) {
  return (
    <Svg size={size}>
      <path d="M6 6l12 12M18 6L6 18" />
    </Svg>
  );
}

export function IconChevron({ size }: IconProps) {
  return (
    <Svg size={size}>
      <path d="M9 6l6 6-6 6" />
    </Svg>
  );
}

export function IconSun({ size }: IconProps) {
  return (
    <Svg size={size}>
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2M12 20v2M2 12h2M20 12h2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />
    </Svg>
  );
}

export function IconMoon({ size }: IconProps) {
  return (
    <Svg size={size}>
      <path d="M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z" />
    </Svg>
  );
}

export function IconPencil({ size }: IconProps) {
  return (
    <Svg size={size}>
      <path d="M4 20h4L19 9l-4-4L4 16v4z" />
      <path d="M13.5 6.5l4 4" />
    </Svg>
  );
}

export function IconTrash({ size }: IconProps) {
  return (
    <Svg size={size}>
      <path d="M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13M10 11v6M14 11v6" />
    </Svg>
  );
}

export function IconImage({ size }: IconProps) {
  return (
    <Svg size={size}>
      <rect x="3" y="4" width="18" height="16" rx="3" />
      <circle cx="9" cy="10" r="1.6" />
      <path d="M4 17l5-4.5 4 3.5 3-2.5 4 3.5" />
    </Svg>
  );
}

export function IconPanel({ size }: IconProps) {
  return <Svg size={size}><rect x="3" y="4" width="18" height="16" rx="3" /><path d="M9 4v16" /></Svg>;
}
export function IconFolder({ size }: IconProps) {
  return <Svg size={size}><path d="M2.5 7V6a2 2 0 0 1 2-2H9l2.5 3h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-15a2 2 0 0 1-2-2zM3 9h18" /></Svg>;
}
export function IconSearch({ size }: IconProps) {
  return <Svg size={size}><circle cx="10.5" cy="10.5" r="6.8" /><path d="m16 16 5 5" /></Svg>;
}
export function IconSettings({ size }: IconProps) {
  return <Svg size={size}><path d="m10 2-.6 2.4-2 .9L5.2 4 2.8 8l1.8 1.8v4.4L2.8 16l2.4 4 2.2-1.3 2 .9L10 22h4l.6-2.4 2-.9 2.2 1.3 2.4-4-1.8-1.8V9.8L21.2 8l-2.4-4-2.2 1.3-2-.9L14 2z" /><circle cx="12" cy="12" r="3.5" /></Svg>;
}
export function IconChat({ size }: IconProps) {
  return <Svg size={size}><path d="M6 4h12a3 3 0 0 1 3 3v8a3 3 0 0 1-3 3H9l-5 3v-4a3 3 0 0 1-1-2V7a3 3 0 0 1 3-3Z" /><path d="M8 9h8M8 13h5" /></Svg>;
}
export function IconBranch({ size }: IconProps) {
  return <Svg size={size}><circle cx="6" cy="5" r="2" /><circle cx="18" cy="6" r="2" /><circle cx="6" cy="19" r="2" /><path d="M6 7v10m0-1c0-6 12 0 12-8" /></Svg>;
}
export function IconArrow({ size }: IconProps) {
  return <Svg size={size}><path d="M12 20V4m-7 7 7-7 7 7" /></Svg>;
}
export function IconModel({ size }: IconProps) {
  return <Svg size={size}><path d="m12 2 9 5v10l-9 5-9-5V7zM3 7l9 5 9-5m-9 5v10M7.5 4.5l9 5" /></Svg>;
}
export function IconLightbulb({ size }: IconProps) {
  return <Svg size={size}><path d="M9 17c0-3-4-4-4-8a7 7 0 1 1 14 0c0 4-4 5-4 8zM10 21h4" /></Svg>;
}
export function IconCode({ size }: IconProps) {
  return <Svg size={size}><path d="m7 7-5 5 5 5m10-10 5 5-5 5M14 4l-4 16" /></Svg>;
}
export function IconInfo({ size }: IconProps) {
  return <Svg size={size}><circle cx="12" cy="12" r="9" /><path d="M12 11v5m0-9v.5" /></Svg>;
}
export function IconCheck({ size }: IconProps) {
  return <Svg size={size}><path d="m5 12 4.5 4.5L19 7" /></Svg>;
}

export function Seedling() {
  return (
    <svg width="132" height="100" viewBox="0 0 132 100" fill="none" aria-hidden="true">
      <ellipse cx="66" cy="89" rx="39" ry="4" fill="currentColor" opacity=".09" />
      <g stroke="#21563e" strokeWidth="2.6" strokeLinejoin="round" strokeLinecap="round">
        <path d="M66 53Q64 28 82 21M66 43 52 32" />
        <path d="M65 40C43 45 31 31 30 18c20-2 35 5 35 22Z" fill="#aadc72" />
        <path d="M69 32C70 12 86 7 104 9c-3 17-15 28-35 23Z" fill="#59be80" />
        <path d="M66 42 48 30m21 2 16-11" strokeWidth="2" />
        <path d="M37 72c-6-18 5-29 28-29s34 11 30 29c-3 12-12 16-30 16S41 84 37 72Z" fill="#f1fae6" />
        <path d="M62 68q4 5 8 0" strokeWidth="2.2" />
      </g>
      <g fill="#183e30"><ellipse cx="54" cy="64" rx="2.4" ry="3.5" /><ellipse cx="78" cy="64" rx="2.4" ry="3.5" /></g>
      <path d="M46 71h5m30 0h5" stroke="#ffb28b" strokeWidth="4" strokeLinecap="round" />
      <path d="M17 49q0 8 7 8-7 0-7 8 0-8-7-8 7 0 7-8Zm94-13q0 6 6 6-6 0-6 6 0-6-6-6 6 0 6-6Z" fill="#eab04e" stroke="#eab04e" strokeWidth="1.5" />
    </svg>
  );
}
