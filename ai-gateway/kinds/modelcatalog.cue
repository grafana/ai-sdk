package kinds

// modelCatalogKind stores one stack-configured model catalog. Provider credentials
// are secure values keyed by provider name. Unsupported endpoint, credentials
// selection and compatibility fields stay in the schema for admission to refuse.
modelCatalogKind: {
	kind:         "ModelCatalog"
	folderScoped: false
	secure: [{key: "*", description: "Provider credential, keyed by the provider name"}]
	validation: operations: ["CREATE", "UPDATE"]
	schema: {
		#AllowedSkill: {
			type:      string
			skillId:   string
			versions?: [...string]
		}
		#SkillsPolicy: {
			allow: [...#AllowedSkill]
		}
		#ServerFallbacks: {
			models?: [...string]
			allowDefault?: bool
		}
		#Target: {
			provider:         string
			publisher?:       string
			model:            string
			skills?:          #SkillsPolicy
			serverFallbacks?: #ServerFallbacks
		}
		#Provider: {
			type:                       string
			region?:                    string
			publisher?:                 string
			project?:                   string
			location?:                  string
			auth?:                      string
			apiKeyEnv?:                 string
			serviceAccountKeyEnv?:      string
			tokenURI?:                  string
			token_uri?:                 string
			credentialFile?:            string
			quotaProject?:              string
			baseURL?:                   string
			providerName?:              string
			supportsStructuredOutputs?: bool
			useMaxCompletionTokens?: bool
			serveAllModels?:             bool
			modelBlocklist?:             [...string]
		}
		#Model: {
			name:         string
			description?: string
			aliases?: [...string]
			primary: #Target
			fallback?: [...#Target]
		}
		spec: {
			providers:                       [string]: #Provider
			models:                          [string]: #Model
			allowClientObservabilityOptOut?: bool
		}
	}
}
