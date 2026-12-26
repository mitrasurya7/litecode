import { cn } from '../lib/utils';

interface FolderIconProps {
  name?: string;
  open?: boolean;
  className?: string;
}

interface FileIconProps {
  name: string;
  className?: string;
}

function baseName(path: string): string {
  const clean = path.replace(/\/+$/, '');
  const idx = clean.lastIndexOf('/');
  return (idx >= 0 ? clean.slice(idx + 1) : clean).toLowerCase();
}

export function FolderIcon({ open = false, className }: FolderIconProps) {
  const cls = cn('size-4 shrink-0', className);

  if (open) {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <path
          d="M1.8 4.2A1.2 1.2 0 0 1 3 3h2.85c.35 0 .68.16.9.44l.65.81h5.6a1.2 1.2 0 0 1 1.2 1.2V7H3.1L1.8 11.7V4.2Z"
          stroke="currentColor"
          strokeWidth="1.2"
          strokeLinejoin="round"
        />
        <path
          d="M2.9 7h11.3a.75.75 0 0 1 .73.93l-1 4.2a1.1 1.1 0 0 1-1.07.87H2.7a.85.85 0 0 1-.83-1.05L2.9 7Z"
          fill="currentColor"
          fillOpacity="0.14"
          stroke="currentColor"
          strokeWidth="1.2"
          strokeLinejoin="round"
        />
      </svg>
    );
  }

  return (
    <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
      <path
        d="M1.8 4.2A1.2 1.2 0 0 1 3 3h2.85c.35 0 .68.16.9.44l.65.81H13a1.2 1.2 0 0 1 1.2 1.2v6.35A1.2 1.2 0 0 1 13 13H3a1.2 1.2 0 0 1-1.2-1.2V4.2Z"
        fill="currentColor"
        fillOpacity="0.12"
        stroke="currentColor"
        strokeWidth="1.2"
        strokeLinejoin="round"
      />
      <path d="M1.8 6h12.4" stroke="currentColor" strokeOpacity="0.4" strokeWidth="1" />
    </svg>
  );
}

function TestFlaskIcon({ className }: { className: string }) {
  return (
    <svg viewBox="0 0 16 16" fill="none" className={className} aria-hidden="true">
      <path
        d="M4.75 9.9h6.5l1.15 2.05a1.15 1.15 0 0 1-1 1.7H4.6a1.15 1.15 0 0 1-1-1.7L4.75 9.9Z"
        fill="currentColor"
        fillOpacity="0.16"
      />
      <path
        d="M5.75 2.1h4.5M6.7 2.1v3.45L3.55 11.7a1.35 1.35 0 0 0 1.18 2h6.54a1.35 1.35 0 0 0 1.18-2L9.3 5.55V2.1"
        stroke="currentColor"
        strokeWidth="1.25"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <circle cx="6.7" cy="11.8" r="0.65" fill="currentColor" />
      <circle cx="9.2" cy="11.2" r="0.55" fill="currentColor" />
    </svg>
  );
}

function LockIcon({ className }: { className: string }) {
  return (
    <svg viewBox="0 0 16 16" fill="none" className={className} aria-hidden="true">
      <path
        d="M5.3 7V5.3a2.7 2.7 0 0 1 5.4 0V7"
        stroke="currentColor"
        strokeWidth="1.35"
        strokeLinecap="round"
      />
      <rect
        x="3.2"
        y="6.9"
        width="9.6"
        height="6.8"
        rx="1.6"
        fill="currentColor"
        fillOpacity="0.12"
        stroke="currentColor"
        strokeWidth="1.25"
      />
      <circle cx="8" cy="10.2" r="0.95" fill="currentColor" />
    </svg>
  );
}

function ReactAtomIcon({ className }: { className: string }) {
  return (
    <svg viewBox="0 0 16 16" fill="none" className={className} aria-hidden="true">
      <circle cx="8" cy="8" r="1.25" fill="currentColor" />
      <ellipse cx="8" cy="8" rx="6.2" ry="2.35" stroke="currentColor" strokeWidth="1.1" />
      <ellipse cx="8" cy="8" rx="6.2" ry="2.35" transform="rotate(60 8 8)" stroke="currentColor" strokeWidth="1.1" />
      <ellipse cx="8" cy="8" rx="6.2" ry="2.35" transform="rotate(-60 8 8)" stroke="currentColor" strokeWidth="1.1" />
    </svg>
  );
}

function GearIcon({ className }: { className: string }) {
  return (
    <svg viewBox="0 0 16 16" fill="none" className={className} aria-hidden="true">
      <path
        d="M6.85 1.8h2.3l.35 1.55c.42.12.82.29 1.18.5l1.38-.82 1.62 1.62-.82 1.38c.21.36.38.76.5 1.18l1.54.35v2.3l-1.54.35c-.12.42-.29.82-.5 1.18l.82 1.38-1.62 1.62-1.38-.82c-.36.21-.76.38-1.18.5l-.35 1.54h-2.3l-.35-1.54a4.7 4.7 0 0 1-1.18-.5l-1.38.82-1.62-1.62.82-1.38a4.7 4.7 0 0 1-.5-1.18L1.8 9.15v-2.3l1.55-.35c.12-.42.29-.82.5-1.18l-.82-1.38 1.62-1.62 1.38.82c.36-.21.76-.38 1.18-.5L6.85 1.8Z"
        fill="currentColor"
        fillOpacity="0.12"
        stroke="currentColor"
        strokeWidth="1.15"
        strokeLinejoin="round"
      />
      <circle cx="8" cy="8" r="2.1" stroke="currentColor" strokeWidth="1.2" />
    </svg>
  );
}

function TypeScriptBoxIcon({ className }: { className: string }) {
  return (
    <svg viewBox="0 0 16 16" fill="none" className={className} aria-hidden="true">
      <rect
        x="1.5"
        y="1.5"
        width="13"
        height="13"
        rx="2.4"
        fill="currentColor"
        fillOpacity="0.1"
        stroke="currentColor"
        strokeWidth="1.2"
      />
      <path d="M4.1 6.9h4.1M6.15 6.9v4.8" stroke="currentColor" strokeWidth="1.35" strokeLinecap="round" />
      <path
        d="M12.1 8c-.24-.52-.74-.82-1.42-.82-.85 0-1.4.4-1.4 1.04 0 .58.45.9 1.3 1.08l.48.12c.8.18 1.2.52 1.2 1.12 0 .78-.65 1.24-1.6 1.24-.82 0-1.4-.34-1.64-.94"
        stroke="currentColor"
        strokeWidth="1.25"
        strokeLinecap="round"
      />
    </svg>
  );
}

export function FileIcon({ name, className }: FileIconProps) {
  const base = baseName(name);
  const dot = base.lastIndexOf('.');
  const ext = dot > 0 ? base.slice(dot + 1) : '';
  const cls = cn('size-4 shrink-0', className);

  // --- Exact / special filenames ---
  if (base === 'go.mod') {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <path
          d="M8 1.7 13.5 4.85v6.3L8 14.3 2.5 11.15v-6.3L8 1.7Z"
          fill="currentColor"
          fillOpacity="0.12"
          stroke="currentColor"
          strokeWidth="1.2"
          strokeLinejoin="round"
        />
        <path d="M2.6 4.9 8 8l5.4-3.1M8 8v6.2" stroke="currentColor" strokeWidth="1.15" strokeLinejoin="round" />
      </svg>
    );
  }
  if (
    base === 'go.sum' ||
    base === 'package-lock.json' ||
    base === 'yarn.lock' ||
    base === 'pnpm-lock.yaml' ||
    base === 'bun.lock' ||
    base === 'bun.lockb' ||
    base === 'cargo.lock' ||
    ext === 'lock'
  ) {
    return <LockIcon className={cls} />;
  }
  if (base === 'package.json') {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <path
          d="M8 1.6 13.5 4.8v6.4L8 14.4 2.5 11.2V4.8L8 1.6Z"
          fill="currentColor"
          fillOpacity="0.12"
          stroke="currentColor"
          strokeWidth="1.2"
          strokeLinejoin="round"
        />
        <path d="M5.7 10.5V5.5l4.6 5V5.5" stroke="currentColor" strokeWidth="1.35" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    );
  }
  if (base === 'tsconfig.json' || /^tsconfig\..+\.json$/.test(base)) {
    return <TypeScriptBoxIcon className={cls} />;
  }
  if (/^vite\.config\./.test(base)) {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <path
          d="M9.6 1.7 4.2 8.7h3.5l-1.3 5.6 5.4-7H8.3l1.3-5.6Z"
          fill="currentColor"
          fillOpacity="0.14"
          stroke="currentColor"
          strokeWidth="1.25"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  if (/^tailwind\.config\./.test(base)) {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <path
          d="M4.8 6.8c.55-2 1.9-3 4-3 2.5 0 3 1.75 4.2 2.05.9.22 1.7-.08 2.35-.9-.55 2-1.9 3-4 3-2.5 0-3-1.75-4.2-2.05-.9-.22-1.7.08-2.35.9ZM1.2 10.6c.55-2 1.9-3 4-3 2.5 0 3 1.75 4.2 2.05.9.22 1.7-.08 2.35-.9-.55 2-1.9 3-4 3-2.5 0-3-1.75-4.2-2.05-.9-.22-1.7.08-2.35.9Z"
          fill="currentColor"
          fillOpacity="0.2"
          stroke="currentColor"
          strokeWidth="0.9"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  if (base === '.gitignore' || base === '.gitattributes' || base === '.gitmodules' || base === '.gitkeep') {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <circle cx="4.5" cy="3.8" r="1.65" stroke="currentColor" strokeWidth="1.25" />
        <circle cx="4.5" cy="12.2" r="1.65" stroke="currentColor" strokeWidth="1.25" />
        <circle cx="11.5" cy="5.8" r="1.65" stroke="currentColor" strokeWidth="1.25" />
        <path d="M4.5 5.5v5M11.5 7.5c0 2.2-2.4 2.8-7 3" stroke="currentColor" strokeWidth="1.25" strokeLinecap="round" />
      </svg>
    );
  }
  if (
    base === 'makefile' ||
    base === 'gnumakefile' ||
    base === 'justfile' ||
    base === 'cmakelists.txt' ||
    base === 'cargo.toml'
  ) {
    return <GearIcon className={cls} />;
  }
  if (
    base === 'dockerfile' ||
    base.startsWith('dockerfile.') ||
    base === '.dockerignore' ||
    /^docker-compose\.|^compose\.ya?ml$/.test(base)
  ) {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <rect x="4" y="5.2" width="2" height="1.9" rx="0.3" stroke="currentColor" strokeWidth="1.05" />
        <rect x="6.6" y="5.2" width="2" height="1.9" rx="0.3" stroke="currentColor" strokeWidth="1.05" />
        <rect x="9.2" y="5.2" width="2" height="1.9" rx="0.3" stroke="currentColor" strokeWidth="1.05" />
        <rect x="6.6" y="2.8" width="2" height="1.9" rx="0.3" stroke="currentColor" strokeWidth="1.05" />
        <path
          d="M1.8 8.4h10.5c.85 0 1.55-.35 1.95-.95.28.8.15 1.9-.48 2.65-1.1 1.3-3 2.4-5.85 2.4-3.75 0-6.12-1.6-6.12-4.1Z"
          fill="currentColor"
          fillOpacity="0.14"
          stroke="currentColor"
          strokeWidth="1.2"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  if (base === '.env' || base.startsWith('.env.')) {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <circle cx="5.7" cy="8" r="2.9" fill="currentColor" fillOpacity="0.12" stroke="currentColor" strokeWidth="1.35" />
        <path d="M8.6 8h5.5M11.9 8v2.1M13.9 8v1.6" stroke="currentColor" strokeWidth="1.35" strokeLinecap="round" />
      </svg>
    );
  }
  if (base.startsWith('readme')) {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <circle cx="8" cy="8" r="6.1" fill="currentColor" fillOpacity="0.1" stroke="currentColor" strokeWidth="1.25" />
        <circle cx="8" cy="5.1" r="0.85" fill="currentColor" />
        <path d="M8 7.2v3.9" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" />
      </svg>
    );
  }
  if (base === 'license' || base.startsWith('license.') || base === 'copying') {
    return (
      <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
        <path
          d="M8 1.8 13.2 4v3.8c0 3.1-2.2 5.4-5.2 6.4-3-1-5.2-3.3-5.2-6.4V4L8 1.8Z"
          fill="currentColor"
          fillOpacity="0.12"
          stroke="currentColor"
          strokeWidth="1.25"
          strokeLinejoin="round"
        />
        <path d="M6 8l1.4 1.4L10.3 6.5" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    );
  }

  // --- Test files ---
  if (
    base.endsWith('_test.go') ||
    /\.(test|spec)\.(tsx|jsx|ts|js|mjs|cjs)$/.test(base) ||
    /^(test_.+|.+_test)\.py$/.test(base)
  ) {
    return <TestFlaskIcon className={cls} />;
  }

  // --- Extensions ---
  switch (ext) {
    case 'go':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path d="M1.1 6.2h2.1M1.5 8.1h1.7M1.9 10h1.3" stroke="currentColor" strokeWidth="1.1" strokeLinecap="round" />
          <path
            d="M8.5 5.9a2.55 2.55 0 1 0 .2 4.3V8.2H6.9"
            stroke="currentColor"
            strokeWidth="1.45"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <ellipse cx="12.45" cy="8.1" rx="2.05" ry="2.55" stroke="currentColor" strokeWidth="1.45" />
        </svg>
      );

    case 'ts':
    case 'mts':
    case 'cts':
      return <TypeScriptBoxIcon className={cls} />;

    case 'tsx':
    case 'jsx':
      return <ReactAtomIcon className={cls} />;

    case 'js':
    case 'mjs':
    case 'cjs':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <rect
            x="1.5"
            y="1.5"
            width="13"
            height="13"
            rx="2.4"
            fill="currentColor"
            fillOpacity="0.1"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path
            d="M7.3 6.8v3.6c0 .95-.55 1.48-1.42 1.48-.56 0-1.02-.24-1.26-.66"
            stroke="currentColor"
            strokeWidth="1.35"
            strokeLinecap="round"
          />
          <path
            d="M12.1 8c-.24-.52-.74-.82-1.42-.82-.85 0-1.4.4-1.4 1.04 0 .58.45.9 1.3 1.08l.48.12c.8.18 1.2.52 1.2 1.12 0 .78-.65 1.24-1.6 1.24-.82 0-1.4-.34-1.64-.94"
            stroke="currentColor"
            strokeWidth="1.25"
            strokeLinecap="round"
          />
        </svg>
      );

    case 'html':
    case 'htm':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M2.5 2h11l-1 10.4L8 14l-4.5-1.6L2.5 2Z"
            fill="currentColor"
            fillOpacity="0.1"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path
            d="M10.5 5.1H5.6l.22 2.3h4.45l-.35 3.3-1.92.6-1.92-.6-.13-1.3"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );

    case 'css':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M2.5 2h11l-1 10.4L8 14l-4.5-1.6L2.5 2Z"
            fill="currentColor"
            fillOpacity="0.1"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path
            d="M5.5 5.1h5L9.2 7.3h1.05l-.32 3.3-1.93.62-1.93-.62-.12-1.25"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );

    case 'scss':
    case 'sass':
    case 'less':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <rect
            x="1.8"
            y="1.8"
            width="12.4"
            height="12.4"
            rx="2.6"
            fill="currentColor"
            fillOpacity="0.1"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path
            d="M10.5 5.6c-.45-.62-1.22-.95-2.25-.95-1.32 0-2.2.62-2.2 1.55 0 .88.7 1.35 1.95 1.62l.7.15c1.22.28 1.85.78 1.85 1.68 0 1.12-.98 1.82-2.4 1.82-1.22 0-2.1-.45-2.55-1.25"
            stroke="currentColor"
            strokeWidth="1.35"
            strokeLinecap="round"
          />
        </svg>
      );

    case 'json':
    case 'jsonc':
    case 'json5':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M6.1 3c-1.05 0-1.6.58-1.6 1.62v1.72c0 .85-.46 1.38-1.25 1.66.79.28 1.25.81 1.25 1.66v1.72c0 1.04.55 1.62 1.6 1.62M9.9 3c1.05 0 1.6.58 1.6 1.62v1.72c0 .85.46 1.38 1.25 1.66-.79.28-1.25.81-1.25 1.66v1.72c0 1.04-.55 1.62-1.6 1.62"
            stroke="currentColor"
            strokeWidth="1.4"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );

    case 'md':
    case 'mdx':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <rect
            x="1.5"
            y="3.2"
            width="13"
            height="9.6"
            rx="1.8"
            fill="currentColor"
            fillOpacity="0.1"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path d="M3.7 10.4V5.8l2 2.2 2-2.2v4.6" stroke="currentColor" strokeWidth="1.25" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M11.3 5.8v4.3m0 0-1.45-1.5m1.45 1.5 1.45-1.5" stroke="currentColor" strokeWidth="1.25" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      );

    case 'py':
    case 'pyi':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M8 2.1c-2.2 0-2.4 1-2.4 1v1.6h2.6v.6H4.3S2.4 5.1 2.4 7.7s1.6 2.4 1.6 2.4h1.1V8.6s-.1-1.4 1.4-1.4h2.5s1.4 0 1.4-1.4V3.4S10.6 2.1 8 2.1Z"
            fill="currentColor"
            fillOpacity="0.14"
            stroke="currentColor"
            strokeWidth="1.1"
            strokeLinejoin="round"
          />
          <circle cx="6.7" cy="3.6" r="0.6" fill="currentColor" />
          <path
            d="M8 13.9c2.2 0 2.4-1 2.4-1v-1.6H7.8v-.6h3.9s1.9.2 1.9-2.4S12 5.9 12 5.9h-1.1v1.5s.1 1.4-1.4 1.4H7s-1.4 0-1.4 1.4v2.4s-.2 1.3 2.4 1.3Z"
            fill="currentColor"
            fillOpacity="0.06"
            stroke="currentColor"
            strokeWidth="1.1"
            strokeLinejoin="round"
          />
          <circle cx="9.3" cy="12.4" r="0.6" fill="currentColor" />
        </svg>
      );

    case 'rs':
      return <GearIcon className={cls} />;

    case 'sh':
    case 'bash':
    case 'zsh':
    case 'fish':
    case 'ps1':
    case 'bat':
    case 'cmd':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <rect
            x="1.6"
            y="2.6"
            width="12.8"
            height="10.8"
            rx="2"
            fill="currentColor"
            fillOpacity="0.1"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path d="M4.5 6.2 6.8 8 4.5 9.8M8.2 10h3.3" stroke="currentColor" strokeWidth="1.35" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      );

    case 'yaml':
    case 'yml':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path d="M2.8 4.2h3.2M7.8 4.2h5.4M4.8 8h3M9.6 8h3.6M4.8 11.8h2.6M9.2 11.8h4" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
        </svg>
      );

    case 'toml':
    case 'ini':
    case 'cfg':
    case 'conf':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path d="M2.5 4.5h11M2.5 8h11M2.5 11.5h11" stroke="currentColor" strokeOpacity="0.55" strokeWidth="1.25" strokeLinecap="round" />
          <circle cx="5.5" cy="4.5" r="1.4" fill="currentColor" />
          <circle cx="10.5" cy="8" r="1.4" fill="currentColor" />
          <circle cx="6.5" cy="11.5" r="1.4" fill="currentColor" />
        </svg>
      );

    case 'sql':
    case 'db':
    case 'sqlite':
    case 'sqlite3':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <ellipse cx="8" cy="4" rx="4.8" ry="1.8" fill="currentColor" fillOpacity="0.14" stroke="currentColor" strokeWidth="1.2" />
          <path d="M3.2 4v8c0 1 2.15 1.8 4.8 1.8s4.8-.8 4.8-1.8V4" stroke="currentColor" strokeWidth="1.2" />
          <path d="M3.2 8c0 1 2.15 1.8 4.8 1.8s4.8-.8 4.8-1.8" stroke="currentColor" strokeWidth="1.15" />
        </svg>
      );

    case 'svg':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path d="M3.2 12.2 8 3l4.8 9.2" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M4.8 9.2h6.4" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" />
          <circle cx="8" cy="3" r="1.25" fill="currentColor" />
          <circle cx="3.2" cy="12.2" r="1.25" fill="currentColor" />
          <circle cx="12.8" cy="12.2" r="1.25" fill="currentColor" />
        </svg>
      );

    case 'png':
    case 'jpg':
    case 'jpeg':
    case 'gif':
    case 'webp':
    case 'ico':
    case 'bmp':
    case 'avif':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <rect
            x="1.8"
            y="2.6"
            width="12.4"
            height="10.8"
            rx="1.8"
            fill="currentColor"
            fillOpacity="0.1"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <circle cx="5.4" cy="5.8" r="1.1" fill="currentColor" />
          <path d="M2.6 12.4 6.2 8.7l2.2 2 2.2-2.6 2.8 4.3" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      );

    case 'vue':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M1.8 3h2.6L8 9.4 11.6 3h2.6L8 13.6 1.8 3Z"
            fill="currentColor"
            fillOpacity="0.12"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path d="M4.4 3 8 9.4 11.6 3" stroke="currentColor" strokeWidth="1.1" strokeLinejoin="round" />
        </svg>
      );

    case 'svelte':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M11.6 3.5c-1.2-1.1-3-1.2-4.3-.4L4.6 4.8C3.4 5.6 3 7.2 3.8 8.4c.2.3.5.6.8.8-.3.5-.4 1.1-.2 1.7.4 1.4 1.9 2.2 3.4 1.8.4-.1.8-.3 1.1-.5l2.7-1.7c1.2-.8 1.6-2.4.8-3.6-.2-.3-.5-.6-.8-.8.3-.5.4-1.1.2-1.7-.1-.3-.2-.6-.2-.9Z"
            fill="currentColor"
            fillOpacity="0.12"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
        </svg>
      );

    case 'c':
    case 'h':
    case 'cpp':
    case 'cc':
    case 'cxx':
    case 'hpp':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M8 1.6 13.6 4.8v6.4L8 14.4 2.4 11.2V4.8L8 1.6Z"
            fill="currentColor"
            fillOpacity="0.12"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path d="M10.2 6.2a2.5 2.5 0 1 0 0 3.6" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" />
        </svg>
      );

    case 'java':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M3 6.2h7.6v3.7a3.2 3.2 0 0 1-3.2 3.2H6.2A3.2 3.2 0 0 1 3 9.9V6.2Z"
            fill="currentColor"
            fillOpacity="0.12"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path d="M10.6 7h1.4a1.4 1.4 0 0 1 0 2.8h-1.4M5.4 4.3c0-.8.8-.8.8-1.6M8.2 4.3c0-.8.8-.8.8-1.6" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" />
        </svg>
      );

    case 'kt':
    case 'kts':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M3 2.5h10L7.8 7.8 13 13.5H3v-11Z"
            fill="currentColor"
            fillOpacity="0.12"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
        </svg>
      );

    case 'rb':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M4.3 3h7.4l2.3 3.4L8 13.6 2 6.4 4.3 3Z"
            fill="currentColor"
            fillOpacity="0.12"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path d="M2 6.4h12M5.5 3l2.5 10.6L10.5 3" stroke="currentColor" strokeOpacity="0.55" strokeWidth="0.95" strokeLinejoin="round" />
        </svg>
      );

    case 'php':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <ellipse cx="8" cy="8" rx="6.5" ry="4.1" fill="currentColor" fillOpacity="0.12" stroke="currentColor" strokeWidth="1.15" />
          <path
            d="M4.6 9.5V6.5h1.2a.95.95 0 0 1 0 1.9H4.6M7.5 9.5V6.5m0 1.4h1.4m0-1.4v3M10.6 9.5V6.5h1.2a.95.95 0 0 1 0 1.9h-1.2"
            stroke="currentColor"
            strokeWidth="1"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );

    case 'xml':
    case 'plist':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path d="M5.2 4.6 2.2 8l3 3.4M10.8 4.6 13.8 8l-3 3.4M9 3.6 7 12.4" stroke="currentColor" strokeWidth="1.35" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      );

    case 'pdf':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M3.5 2h6l3 3v9h-9V2Z"
            fill="currentColor"
            fillOpacity="0.12"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path d="M9.5 2v3h3M5.7 9.5h4.6M5.7 11.7h3" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" />
        </svg>
      );

    case 'zip':
    case 'tar':
    case 'gz':
    case 'tgz':
    case 'deb':
    case 'rpm':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <rect
            x="2.2"
            y="3"
            width="11.6"
            height="10"
            rx="1.6"
            fill="currentColor"
            fillOpacity="0.12"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path d="M2.4 6.5h11.2M6.8 6.5V10h2.4V6.5" stroke="currentColor" strokeWidth="1.2" strokeLinejoin="round" />
        </svg>
      );

    case 'txt':
    case 'log':
    case 'csv':
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M3.5 2h6l3 3v9h-9V2Z"
            fill="currentColor"
            fillOpacity="0.1"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path d="M9.5 2v3h3M5.6 7.8h4.8M5.6 10.3h3.6" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" />
        </svg>
      );

    default:
      return (
        <svg viewBox="0 0 16 16" fill="none" className={cls} aria-hidden="true">
          <path
            d="M3.5 2h5.8l3.2 3.2V14h-9V2Z"
            fill="currentColor"
            fillOpacity="0.08"
            stroke="currentColor"
            strokeOpacity="0.7"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path d="M9.3 2v3.2h3.2" stroke="currentColor" strokeOpacity="0.7" strokeWidth="1.2" strokeLinejoin="round" />
        </svg>
      );
  }
}
