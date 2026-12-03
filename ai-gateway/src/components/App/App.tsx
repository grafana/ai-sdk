import React from 'react';
import { Route, Routes } from 'react-router-dom';
import { AppRootProps } from '@grafana/data';
import { ROUTES } from '../../constants';

const Overview = React.lazy(() => import('../../pages/Overview'));
const CatalogList = React.lazy(() => import('../../pages/CatalogList'));
const ConnectCodingAgents = React.lazy(() => import('../../pages/ConnectCodingAgents'));
const CatalogPage = React.lazy(() => import('../../pages/CatalogPage'));
const NewCatalog = React.lazy(() => import('../../pages/NewCatalog'));

function App(props: AppRootProps) {
  return (
    <Routes>
      <Route path={ROUTES.Catalogs} element={<CatalogList />} />
      <Route path={ROUTES.ConnectCodingAgents} element={<ConnectCodingAgents />} />
      <Route path={ROUTES.NewCatalog} element={<NewCatalog />} />
      <Route path={`${ROUTES.EditCatalog}/:name`} element={<CatalogPage />} />
      <Route path="*" element={<Overview />} />
    </Routes>
  );
}

export default App;
