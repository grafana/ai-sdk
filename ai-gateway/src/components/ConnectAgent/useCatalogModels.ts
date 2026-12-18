import { useEffect, useState } from 'react';
import { listServedCatalogModels, ServedCatalogModel } from '../../api/modelCatalogs';

type ModelListResult = { kind: 'ready'; models: ServedCatalogModel[] } | { kind: 'error' };

export function useCatalogModels(catalog: string | undefined, enabled: boolean) {
  const [load, setLoad] = useState<{ catalog?: string; result?: ModelListResult }>({ catalog });

  if (catalog !== load.catalog) {
    setLoad({ catalog });
  }

  useEffect(() => {
    if (!enabled || !load.catalog || load.result) {
      return;
    }
    const controller = new AbortController();
    listServedCatalogModels(load.catalog, controller.signal).then(
      (models) => {
        if (!controller.signal.aborted) {
          setLoad({ catalog: load.catalog, result: { kind: 'ready', models } });
        }
      },
      () => {
        if (!controller.signal.aborted) {
          setLoad({ catalog: load.catalog, result: { kind: 'error' } });
        }
      }
    );
    return () => controller.abort();
  }, [enabled, load]);

  return { result: load.result, retry: () => setLoad({ catalog }) };
}
