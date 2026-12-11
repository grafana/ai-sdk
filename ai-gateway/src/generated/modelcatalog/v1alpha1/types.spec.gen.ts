// Code generated - EDITING IS FUTILE. DO NOT EDIT.

export interface Provider {
	type: string;
	region?: string;
	publisher?: string;
	project?: string;
	location?: string;
	auth?: string;
	apiKeyEnv?: string;
	serviceAccountKeyEnv?: string;
	tokenURI?: string;
	token_uri?: string;
	credentialFile?: string;
	quotaProject?: string;
	baseURL?: string;
	providerName?: string;
	supportsStructuredOutputs?: boolean;
	useMaxCompletionTokens?: boolean;
	serveAllModels?: boolean;
	modelBlocklist?: string[];
}

export const defaultProvider = (): Provider => ({
	type: "",
});

export interface Model {
	name: string;
	description?: string;
	aliases?: string[];
	primary: Target;
	fallback?: Target[];
}

export const defaultModel = (): Model => ({
	name: "",
	primary: defaultTarget(),
});

export interface Target {
	provider: string;
	publisher?: string;
	model: string;
	skills?: SkillsPolicy;
	serverFallbacks?: ServerFallbacks;
}

export const defaultTarget = (): Target => ({
	provider: "",
	model: "",
});

export interface SkillsPolicy {
	allow: AllowedSkill[];
}

export const defaultSkillsPolicy = (): SkillsPolicy => ({
	allow: [],
});

export interface AllowedSkill {
	type: string;
	skillId: string;
	versions?: string[];
}

export const defaultAllowedSkill = (): AllowedSkill => ({
	type: "",
	skillId: "",
});

export interface ServerFallbacks {
	models?: string[];
	allowDefault?: boolean;
}

export const defaultServerFallbacks = (): ServerFallbacks => ({
});

export interface Spec {
	providers: Record<string, Provider>;
	models: Record<string, Model>;
	allowClientObservabilityOptOut?: boolean;
}

export const defaultSpec = (): Spec => ({
	providers: {},
	models: {},
});

