import { FolderOpen, SquareTerminal } from 'lucide-react';
import { cn } from '../lib/utils';
import { AntigravityMark } from './ModelPickerPopover';

const JETBRAINS_COLORS: Record<string, { label: string; from: string; to: string }> = {
  goland: { label: 'GO', from: '#087CFA', to: '#B74AF7' },
  webstorm: { label: 'WS', from: '#07C3F2', to: '#087CFA' },
  idea: { label: 'IJ', from: '#FE315D', to: '#087CFA' },
  pycharm: { label: 'PC', from: '#21D789', to: '#FCF84A' },
};

/** Brand icon for each IDE ID returned by GET /api/ides. */
export function IDEIcon({ id, className }: { id: string; className?: string }) {
  const cls = cn('size-3.5 shrink-0', className);

  switch (id) {
    case 'zed':
      return (
        <svg viewBox="0 0 32 32" fill="none" className={cls} aria-hidden="true">
          <path
            fillRule="evenodd"
            clipRule="evenodd"
            d="M2.93144 1.95429C2.39177 1.95429 1.95429 2.39177 1.95429 2.93144V24.4286H0V2.93144C0 1.31245 1.31245 0 2.93144 0H29.112C30.4178 0 31.0718 1.57879 30.1484 2.50214L14.0237 18.6268H18.5658V16.6115H20.5201V19.1154C20.5201 19.9249 19.8638 20.5811 19.0543 20.5811H12.0694L8.71049 23.9401H23.9401V11.7257H25.8944V23.9401C25.8944 25.0194 25.0194 25.8944 23.9401 25.8944H6.7562L3.33618 29.3144H28.3372C28.8769 29.3144 29.3144 28.8769 29.3144 28.3372V6.84002H31.2687V28.3372C31.2687 29.9562 29.9562 31.2687 28.3372 31.2687H2.15667C0.850848 31.2687 0.196896 29.6899 1.12024 28.7665L17.1839 12.7029H12.7029V14.6572H10.7486V12.2143C10.7486 11.4048 11.4048 10.7486 12.2143 10.7486H19.1382L22.5582 7.32859H7.32859V19.5429H5.3743V7.32859C5.3743 6.24927 6.24927 5.3743 7.32859 5.3743H24.5125L27.9325 1.95429H2.93144Z"
            fill="currentColor"
          />
        </svg>
      );

    case 'code':
    case 'code-insiders':
    case 'codium': {
      const color = id === 'code-insiders' ? '#24BFA5' : id === 'codium' ? '#6BA8E5' : '#007ACC';
      return (
        <svg viewBox="0 0 24 24" fill="none" className={cls} aria-hidden="true">
          <path
            d="M17.5 2.3 9.2 9.9 4.5 6.4 2.5 7.6v8.8l2 1.2 4.7-3.5 8.3 7.6 4-1.9V4.2l-4-1.9Zm0 5.4v8.6L12 12l5.5-4.3Z"
            fill={color}
          />
        </svg>
      );
    }

    case 'cursor':
      return (
        <svg viewBox="0 0 24 24" fill="none" className={cls} aria-hidden="true">
          <path
            d="M12 2 20.5 7v10L12 22l-8.5-5V7L12 2Z"
            fill="#18181B"
            stroke="#E4E4E7"
            strokeWidth="1.5"
          />
          <path d="M12 2v10l8.5-5L12 2Zm0 10L3.5 17 12 22V12Z" fill="#E4E4E7" fillOpacity="0.85" />
        </svg>
      );

    case 'windsurf':
      return (
        <svg viewBox="0 0 24 24" fill="none" className={cls} aria-hidden="true">
          <path
            d="M3 6.5c3.5 0 5.5 2.2 7.5 5s4 5 7.5 5H21"
            stroke="#09B6A2"
            strokeWidth="2.4"
            strokeLinecap="round"
          />
          <path
            d="M3 12c3.5 0 5.5 2.2 7.5 5s4 3 7.5 3H21"
            stroke="#09B6A2"
            strokeWidth="2.2"
            strokeLinecap="round"
            strokeOpacity="0.55"
          />
        </svg>
      );

    case 'antigravity':
      return <AntigravityMark className={cls} />;

    case 'subl':
      return (
        <svg viewBox="0 0 24 24" fill="none" className={cls} aria-hidden="true">
          <path d="M19 4.5 5 9v3.5L19 8V4.5Z" fill="#FF9800" />
          <path d="M5 12.5 19 17v-3.5L5 9v3.5Z" fill="#F57C00" />
          <path d="M19 17 5 21.5V18l14-4.5V17Z" fill="#FF9800" fillOpacity="0.85" />
        </svg>
      );

    case 'file-manager':
    case 'finder':
    case 'explorer':
      return <FolderOpen className={cn(cls, 'text-muted-foreground')} />;

    case 'gnome-terminal':
    case 'konsole':
    case 'ghostty':
    case 'kitty':
    case 'alacritty':
    case 'wezterm':
    case 'xfce4-terminal':
    case 'tilix':
    case 'foot':
    case 'x-terminal-emulator':
    case 'xterm':
    case 'macos-terminal':
    case 'iterm':
    case 'wt':
    case 'powershell':
    case 'cmd':
      return <SquareTerminal className={cn(cls, 'text-muted-foreground')} />;

    default: {
      const jb = JETBRAINS_COLORS[id];
      if (jb) {
        return (
          <span
            className={cn(
              'inline-flex items-center justify-center rounded-[3px] text-[7.5px] font-bold leading-none text-white',
              cls,
            )}
            style={{ background: `linear-gradient(135deg, ${jb.from}, ${jb.to})` }}
          >
            {jb.label}
          </span>
        );
      }
      return <FolderOpen className={cn(cls, 'text-muted-foreground')} />;
    }
  }
}
