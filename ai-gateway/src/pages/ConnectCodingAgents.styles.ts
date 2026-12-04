import { css } from '@emotion/css';
import type { GrafanaTheme2 } from '@grafana/data';

export const getStyles = (theme: GrafanaTheme2) => {
  const header = {
    display: 'flex',
    justifyContent: 'space-between',
    alignItems: 'center',
    flexWrap: 'wrap' as const,
    gap: theme.spacing(1.5),
  };
  return {
    page: css({ maxWidth: 880, minWidth: 0 }),
    guide: css({
      display: 'grid',
      gap: theme.spacing(2),
      padding: theme.spacing(2.5),
      border: `1px solid ${theme.colors.border.weak}`,
      borderRadius: theme.shape.radius.default,
      backgroundColor: theme.colors.background.secondary,
      minWidth: 0,
      [theme.breakpoints.down('sm')]: { padding: theme.spacing(1.5) },
    }),
    header: css({ ...header, alignItems: 'end', '& > :last-child': { flex: '0 1 14rem', minWidth: 0 } }),
    agentSelect: css({
      width: '100%',
      minHeight: theme.spacing(4),
      paddingInline: theme.spacing(1),
      font: 'inherit',
      color: theme.colors.text.primary,
      colorScheme: theme.isDark ? 'dark' : 'light',
      backgroundColor: theme.components.input.background,
      border: `1px solid ${theme.components.input.borderColor}`,
      borderRadius: theme.shape.radius.default,
      '&:focus-visible': { outline: `2px solid ${theme.colors.primary.border}`, outlineOffset: 2 },
    }),
    catalogHeader: css(header),
    fields: css({
      display: 'grid',
      minWidth: 0,
      gap: theme.spacing(1.5),
      gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 240px), 1fr))',
      alignItems: 'start',
    }),
    fullRow: css({ gridColumn: '1 / -1', minWidth: 0, overflowWrap: 'anywhere' }),
    result: css({
      gridColumn: '1 / -1',
      minWidth: 0,
      display: 'grid',
      gap: theme.spacing(2),
      borderTop: `1px solid ${theme.colors.border.weak}`,
      paddingTop: theme.spacing(2),
    }),
    modelSummary: css({ display: 'grid', minWidth: 0, gap: theme.spacing(0.5) }),
    modelID: css({
      display: 'block',
      minWidth: 0,
      margin: 0,
      whiteSpace: 'normal',
      overflowWrap: 'anywhere',
      fontFamily: theme.typography.fontFamilyMonospace,
      fontSize: theme.typography.sm.fontSize,
      color: theme.colors.text.secondary,
    }),
  };
};
