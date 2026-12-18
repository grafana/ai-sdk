import pluginJson from './plugin.json';
import { prefixRoute, ROUTES } from './constants';
import { CatalogActions } from './permissions';

test('links to Connect coding agent without hiding the no-access explanation from Viewers', () => {
  const pathOf = (route: ROUTES) =>
    pluginJson.includes.find((page) => page.path.replace('%PLUGIN_ID%', pluginJson.id) === prefixRoute(route));

  expect(pathOf(ROUTES.ConnectCodingAgent)).toMatchObject({
    type: 'page',
    name: 'Connect coding agent',
    addToNav: true,
  });
  expect(pathOf(ROUTES.ConnectCodingAgent)).not.toHaveProperty('action');
  expect(pathOf(ROUTES.Catalogs)).toHaveProperty('action', CatalogActions.Read);
});
