import { css } from '@emotion/css';
import type { GrafanaTheme2 } from '@grafana/data';

export const getStyles = (theme: GrafanaTheme2) => {
  const panel = {
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    backgroundColor: theme.colors.background.secondary,
    minWidth: 0,
  };
  const grid = (min: number) => ({
    display: 'grid',
    gridTemplateColumns: `repeat(auto-fit, minmax(min(100%, ${min}px), 1fr))`,
    gap: theme.spacing(1.5),
    minWidth: 0,
  });

  return {
    page: css({ maxWidth: 1100, display: 'grid', gap: theme.spacing(3), minWidth: 0 }),
    section: css({ display: 'grid', gap: theme.spacing(1.5), minWidth: 0 }),
    sectionHeader: css({
      display: 'flex',
      alignItems: 'flex-start',
      justifyContent: 'space-between',
      flexWrap: 'wrap',
      gap: theme.spacing(1),
    }),
    sectionTitle: css({ display: 'flex', alignItems: 'baseline', gap: theme.spacing(1), minWidth: 0 }),
    number: css({
      color: theme.colors.text.secondary,
      fontSize: theme.typography.sm.fontSize,
      fontFamily: theme.typography.fontFamilyMonospace,
    }),
    agentGrid: css(grid(190)),
    agentTile: css({
      ...panel,
      display: 'grid',
      alignContent: 'start',
      transition: 'border-color 150ms',
      '&[data-selected="true"]': { borderColor: theme.colors.primary.border },
      '&:hover:not([data-disabled="true"])': { borderColor: theme.colors.primary.border },
      '&:focus-within': { outline: `2px solid ${theme.colors.primary.border}`, outlineOffset: 2 },
    }),
    agentLabel: css({
      display: 'grid',
      gridTemplateColumns: 'auto minmax(0, 1fr)',
      alignItems: 'start',
      gap: theme.spacing(1),
      padding: theme.spacing(1.5),
      cursor: 'pointer',
      '&:has(input:disabled)': { cursor: 'default' },
    }),
    agentCheckbox: css({ margin: theme.spacing(0.25, 0, 0), accentColor: theme.colors.primary.main }),
    agentDetails: css({ display: 'grid', minWidth: 0, gap: theme.spacing(0.25), overflowWrap: 'anywhere' }),
    agentNote: css({ margin: theme.spacing(0, 1.5, 1.5) }),
    catalogPanel: css({ ...panel, display: 'grid', gap: theme.spacing(2), padding: theme.spacing(2) }),
    catalogFields: css({ ...grid(255), alignItems: 'start' }),
    fullRow: css({ gridColumn: '1 / -1', minWidth: 0 }),
    catalogSummary: css({
      gridColumn: '1 / -1',
      display: 'grid',
      gap: theme.spacing(1.5),
      borderTop: `1px solid ${theme.colors.border.weak}`,
      paddingTop: theme.spacing(1.5),
      minWidth: 0,
    }),
    summaryRow: css({
      display: 'grid',
      gridTemplateColumns: 'minmax(0, 8rem) minmax(0, 1fr)',
      alignItems: 'baseline',
      gap: theme.spacing(0.75, 1.5),
      [theme.breakpoints.down('sm')]: { gridTemplateColumns: 'minmax(0, 1fr)' },
    }),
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
    optionGrid: css(grid(260)),
    optionPanel: css({
      ...panel,
      display: 'grid',
      alignContent: 'start',
      gap: theme.spacing(1),
      padding: theme.spacing(2),
    }),
    optionHeading: css({ display: 'flex', alignItems: 'center', flexWrap: 'wrap', gap: theme.spacing(0.75, 1) }),
    recommended: css({
      color: theme.colors.text.link,
      fontSize: theme.typography.sm.fontSize,
      fontWeight: theme.typography.fontWeightMedium,
      overflowWrap: 'anywhere',
    }),
    comparisonNote: css({ margin: 0, maxWidth: '75ch' }),
  };
};
