## Decisions

- Use Grafana's existing navigation action and signed-in catalog list. Use the
  selected catalog's existing config route for discovery, not the catalog spec.
- Treat route actions in the browser as UI hints, not per-catalog or terminal
  authorization. The existing Grafana checks are authoritative.
- Reset discovery and the model choice on catalog change or list refresh.
- Show the saved catalog URL and agent availability only. Recipes need
  independent saved-catalog verification.

## Upstream reference

The registered Vercel `@ai-sdk/gateway` 4.0.157 at `71aa4dd0` separates
`getAvailableModels` from inference. The setup page consumes the Grafana
catalog API as-is; there is no upstream app-navigation or RBAC UI to port.
