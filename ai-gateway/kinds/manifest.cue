package kinds

manifest: {
	appName:        "aigateway"
	appDisplayName: "AI Gateway"
	versions: {
		"v1alpha1": v1alpha1
	}
	extraPermissions: {
		accessKinds: []
	}
	roles: {
		"aigateway:catalogreader": {
			title:       "Model catalog reader"
			description: "Read AI Gateway model catalogs"
			kinds: [{kind: "ModelCatalog", permissionSet: "viewer"}]
		}
		"aigateway:catalogwriter": {
			title:       "Model catalog writer"
			description: "Create, update and delete AI Gateway model catalogs"
			kinds: [
				{kind: "ModelCatalog", permissionSet: "editor"},
				{kind: "ModelCatalog/health", verbs: ["get"]},
				{kind: "ModelCatalog/available-models", verbs: ["get"]},
			]
		}
		"aigateway:modelinvoker": {
			title:       "Model invoker"
			description: "Discover and invoke models from AI Gateway model catalogs"
			kinds: [
				{kind: "ModelCatalog", verbs: ["get"]},
				{kind: "ModelCatalog/language-model", verbs: ["get"]},
				{kind: "ModelCatalog/messages", verbs: ["get"]},
				{kind: "ModelCatalog/config", verbs: ["get"]},
				{kind: "ModelCatalog/chat-completions", verbs: ["get"]},
				{kind: "ModelCatalog/responses", verbs: ["get"]},
			]
		}
		"aigateway:middlewarereader": {
			title:       "Middleware reader"
			description: "Read AI Gateway tenant extension configuration"
			kinds: [{kind: "Middleware", permissionSet: "viewer"}]
		}
		"aigateway:middlewarewriter": {
			title:       "Middleware writer"
			description: "Create, update and delete AI Gateway tenant extension configuration"
			kinds: [{kind: "Middleware", permissionSet: "editor"}]
		}
	}
	roleBindings: {
		viewer: ["aigateway:catalogreader", "aigateway:middlewarereader"]
		editor: ["aigateway:modelinvoker"]
		admin: ["aigateway:catalogwriter", "aigateway:middlewarewriter"]
	}
}

v1alpha1: {
	kinds: [modelCatalogKind, middlewareKind]
	served: true
	openapi: paths: {
		"/namespaces/{namespace}/config": get: {
			operationId: "getConfig"
			responses: default: description: "ProviderWire discovery response"
		}
		"/namespaces/{namespace}/v1/chat/completions": post: {
			operationId: "createChatCompletion"
			"x-grafana-long-running": true
			responses: default: description: "OpenAI Chat Completions response"
		}
		"/namespaces/{namespace}/v1/responses": post: {
			operationId: "createResponse"
			"x-grafana-long-running": true
			responses: default: description: "OpenAI Responses response"
		}
		"/namespaces/{namespace}/v1/messages": post: {
			operationId: "createAnthropicMessage"
			"x-grafana-long-running": true
			responses: default: description: "Anthropic Messages response"
		}
		"/namespaces/{namespace}/language-model": post: {
			operationId: "createLanguageModel"
			"x-grafana-long-running": true
			responses: default: description: "ProviderWire language-model response"
		}
		"/namespaces/{namespace}/coding-agent-keys": {
			get: {
				operationId:                            "getCodingAgentKey"
				"x-grafana-declared-authz-resource":    "modelcatalogs"
				"x-grafana-declared-authz-subresource": "messages"
				"x-grafana-declared-authz-verb":        "get"
				responses: default: description: "Coding-agent key metadata"
			}
			post: {
				operationId:                            "createCodingAgentKey"
				"x-grafana-declared-authz-resource":    "modelcatalogs"
				"x-grafana-declared-authz-subresource": "messages"
				"x-grafana-declared-authz-verb":        "get"
				responses: default: description: "New coding-agent key"
			}
			delete: {
				operationId:                            "revokeCodingAgentKey"
				"x-grafana-declared-authz-resource":    "modelcatalogs"
				"x-grafana-declared-authz-subresource": "messages"
				"x-grafana-declared-authz-verb":        "get"
				responses: default: description: "Revocation of the coding-agent key"
			}
		}
		"/namespaces/{namespace}/modelcatalogs/{name}/config": get: {
			operationId:                            "getModelCatalogConfig"
			"x-grafana-declared-authz-resource":    "modelcatalogs"
			"x-grafana-declared-authz-subresource": "config"
			"x-grafana-declared-authz-verb":        "get"
			responses: default: description: "ProviderWire discovery response for the catalog"
		}
		"/namespaces/{namespace}/modelcatalogs/{name}/v1/messages": post: {
			operationId:                            "createModelCatalogAnthropicMessage"
			"x-grafana-declared-authz-resource":    "modelcatalogs"
			"x-grafana-declared-authz-subresource": "messages"
			"x-grafana-declared-authz-verb":        "get"
			"x-grafana-long-running":              true
			responses: default: description: "Anthropic Messages response for the catalog"
		}
		"/namespaces/{namespace}/modelcatalogs/{name}/v1/models": get: {
			operationId:                            "listModelCatalogAnthropicModels"
			"x-grafana-declared-authz-resource":    "modelcatalogs"
			"x-grafana-declared-authz-subresource": "config"
			"x-grafana-declared-authz-verb":        "get"
			parameters: [{
				name:        "anthropic-version"
				in:          "header"
				description: "Selects Anthropic List Models when present; otherwise returns OpenAI List Models"
				schema:      {type: "string"}
			}, {
				name:        "limit"
				in:          "query"
				description: "Anthropic only: models per page, from 1 to 1000. Defaults to 20"
				schema:      {type: "integer"}
			}, {
				name:        "after_id"
				in:          "query"
				description: "Anthropic only: return the page after this model ID"
				schema:      {type: "string"}
			}, {
				name:        "before_id"
				in:          "query"
				description: "Anthropic only: return the page before this model ID"
				schema:      {type: "string"}
			}]
			responses: default: description: "Anthropic or OpenAI List Models response for the catalog"
		}
		"/namespaces/{namespace}/modelcatalogs/{name}/available-models": post: {
			operationId:                            "listModelCatalogProviderModels"
			"x-grafana-declared-authz-resource":    "modelcatalogs"
			"x-grafana-declared-authz-subresource": "available-models"
			"x-grafana-declared-authz-verb":        "get"
			parameters: [{
				name:        "provider"
				in:          "query"
				required:    true
				description: "Name of a saved provider instance"
				schema:      {type: "string", maxLength: 63}
			}]
			responses: default: description: "Bounded model listing for one saved provider"
		}
		"/namespaces/{namespace}/modelcatalogs/{name}/health": post: {
			operationId:                            "checkModelCatalogHealth"
			"x-grafana-declared-authz-resource":    "modelcatalogs"
			"x-grafana-declared-authz-subresource": "health"
			"x-grafana-declared-authz-verb":        "get"
			responses: default: description: "Provider and model listing outcomes for the catalog"
		}
		"/namespaces/{namespace}/modelcatalogs/{name}/language-model": post: {
			operationId:                            "createModelCatalogLanguageModel"
			"x-grafana-declared-authz-resource":    "modelcatalogs"
			"x-grafana-declared-authz-subresource": "language-model"
			"x-grafana-declared-authz-verb":        "get"
			"x-grafana-long-running":              true
			responses: default: description: "ProviderWire language-model response for the catalog"
		}
		"/namespaces/{namespace}/modelcatalogs/{name}/v1/chat/completions": post: {
			operationId:                            "createModelCatalogChatCompletion"
			"x-grafana-declared-authz-resource":    "modelcatalogs"
			"x-grafana-declared-authz-subresource": "chat-completions"
			"x-grafana-declared-authz-verb":        "get"
			"x-grafana-long-running":              true
			responses: default: description: "OpenAI Chat Completions response for the catalog"
		}
		"/namespaces/{namespace}/modelcatalogs/{name}/v1/responses": post: {
			operationId:                            "createModelCatalogResponse"
			"x-grafana-declared-authz-resource":    "modelcatalogs"
			"x-grafana-declared-authz-subresource": "responses"
			"x-grafana-declared-authz-verb":        "get"
			"x-grafana-long-running":              true
			responses: default: description: "OpenAI Responses response for the catalog"
		}
	}
}
