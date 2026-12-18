import { SecureChanges } from '../../api/modelCatalogs';
import { Model, Provider, Spec, Target } from '../../generated/modelcatalog/v1alpha1/types.spec.gen';

/** ProviderType is a provider type a stack catalog accepts. */
export enum ProviderType {
  Anthropic = 'anthropic',
  OpenAI = 'openai',
  OpenAICompatible = 'openai-compatible',
  Vertex = 'vertex',
  Bedrock = 'bedrock',
}

/** PROVIDER_TYPES are the provider types a writer can connect, with their labels. */
export const PROVIDER_TYPES: Array<{ label: string; value: ProviderType }> = [
  { label: 'Anthropic', value: ProviderType.Anthropic },
  { label: 'OpenAI', value: ProviderType.OpenAI },
  { label: 'OpenAI-compatible', value: ProviderType.OpenAICompatible },
  { label: 'Google Vertex AI', value: ProviderType.Vertex },
  { label: 'Amazon Bedrock', value: ProviderType.Bedrock },
];

/** MAX_FALLBACKS is the most fallbacks a model can have: the Gateway tries at most eight providers per call. */
export const MAX_FALLBACKS = 7;

export const VERTEX_ANTHROPIC = 'anthropic';

const MAX_CATALOG_NAME_LENGTH = 253;
const CATALOG_NAME_PATTERN = /^[A-Za-z0-9:_.-]+$/;
const RESERVED_CATALOG_NAMES = ['search', 'trash', 'history', 'query', 'list-keys'];
const PROVIDER_NAME_PATTERN = /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/;
const MAX_PROVIDER_NAME_LENGTH = 63;
const MAX_LISTED_MODEL_ID_LENGTH = 256;
/** MAX_PUBLIC_ID_LENGTH bounds a public model ID or alias. */
export const MAX_PUBLIC_ID_LENGTH = MAX_PROVIDER_NAME_LENGTH + '/'.length + MAX_LISTED_MODEL_ID_LENGTH;
const PUBLIC_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$/;
const VERTEX_MODEL_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._@+-]*$/;
const BEDROCK_REGION = /^(?:[a-z]{2}|eusc)(?:-[a-z0-9]+)+-[0-9]+$/;
const BEDROCK_ID = /^[A-Za-z0-9][A-Za-z0-9._:-]*$/;
const BEDROCK_ARN =
  /^arn:aws(?:-[a-z0-9-]+)?:bedrock:[a-z0-9-]+:(?:[0-9]{12})?:(?:foundation-model|inference-profile|application-inference-profile)\/[A-Za-z0-9][A-Za-z0-9._:-]*$/;

export function bedrockRegionError(region: string): string | undefined {
  return region.length <= 63 && BEDROCK_REGION.test(region) && region === region.trim()
    ? undefined
    : 'Enter an AWS source region, for example us-east-2.';
}

export function bedrockTargetError(id: string): string | undefined {
  const pattern = id.startsWith('arn:') ? BEDROCK_ARN : BEDROCK_ID;
  return id === id.trim() && pattern.test(id) ? undefined : 'Enter a Bedrock model or inference profile ID or ARN.';
}

export function bedrockBlockKey(id: string): string {
  return id.startsWith('arn:') ? id.slice(id.indexOf('/') + 1) : id;
}

/** FieldErrors maps a field to the reason its value can't be saved. */
export type FieldErrors = Record<string, string>;

/** CatalogChange is one change to a catalog: its whole new spec and the secure values the write sends. */
export interface CatalogChange {
  spec: Spec;
  secure: SecureChanges;
}

/** providerTypeLabel returns the label of a provider type. */
export function providerTypeLabel(type: string): string {
  return PROVIDER_TYPES.find((option) => option.value === type)?.label ?? type;
}

/**
 * defaultProviderName returns the name a new provider of a type gets: the
 * type itself, or the type with the first free number when it's taken.
 */
export function defaultProviderName(type: string, taken: string[]): string {
  if (!taken.includes(type)) {
    return type;
  }
  let n = 2;
  while (taken.includes(`${type}-${n}`)) {
    n += 1;
  }
  return `${type}-${n}`;
}

/** modelsOf returns the models whose primary is the provider, by ID. */
export function modelsOf(spec: Spec, provider: string): Array<[string, Model]> {
  return Object.entries(spec.models).filter(([, model]) => model.primary.provider === provider);
}

/** fallbackUsers returns the IDs of other providers' models that fall back to the provider. */
export function fallbackUsers(spec: Spec, provider: string): string[] {
  return Object.entries(spec.models)
    .filter(
      ([, model]) =>
        model.primary.provider !== provider && (model.fallback ?? []).some((target) => target.provider === provider)
    )
    .map(([id]) => id);
}

/** withProvider returns the spec with the named provider added or replaced. */
export function withProvider(spec: Spec, name: string, provider: Provider): Spec {
  return { ...spec, providers: { ...spec.providers, [name]: provider } };
}

/** withoutProvider returns the spec without the named provider and the models whose primary it is. */
export function withoutProvider(spec: Spec, name: string): Spec {
  return {
    ...spec,
    providers: without(spec.providers, name),
    models: Object.fromEntries(Object.entries(spec.models).filter(([, model]) => model.primary.provider !== name)),
  };
}

/**
 * withModel returns the spec with the model added or replaced, without its
 * empty optional fields. Given the model's previous ID, it replaces that
 * model, so the model can change ID.
 */
export function withModel(spec: Spec, id: string, model: Model, previousId?: string): Spec {
  const models = previousId === undefined ? spec.models : without(spec.models, previousId);
  return { ...spec, models: { ...models, [id]: withoutEmptyOptionals(model) } };
}

/** withoutModel returns the spec without the model. */
export function withoutModel(spec: Spec, id: string): Spec {
  return { ...spec, models: without(spec.models, id) };
}

function without<T>(entries: Record<string, T>, name: string): Record<string, T> {
  return Object.fromEntries(Object.entries(entries).filter(([key]) => key !== name));
}

function withoutEmptyOptionals(model: Model): Model {
  const { description, aliases, fallback, ...required } = model;
  return {
    ...required,
    ...(description ? { description } : {}),
    ...(aliases?.length ? { aliases } : {}),
    ...(fallback?.length ? { fallback } : {}),
  };
}

/** quickModel returns the model a provider model is served as by default: under its own ID and name. */
export function quickModel(provider: string, providerModel: string, type?: string): Model {
  return { name: providerModel, primary: targetForProvider(provider, providerModel, type) };
}

export function targetForProvider(provider: string, model: string, type?: string): Target {
  return { provider, model, ...(type === ProviderType.Vertex ? { publisher: VERTEX_ANTHROPIC } : {}) };
}

export function vertexModelIDError(id: string): string | undefined {
  return id.length <= MAX_LISTED_MODEL_ID_LENGTH && VERTEX_MODEL_ID_PATTERN.test(id)
    ? undefined
    : 'Enter the model ID without a publisher or path.';
}

/** keyChange returns the secure values that store a typed key. */
export function keyChange(provider: string, key: string): SecureChanges {
  return { [provider]: { create: key } };
}

/** keyRemoval returns the secure values that delete a removed provider's key, if it has one. */
export function keyRemoval(provider: string, keys: string[]): SecureChanges {
  return keys.includes(provider) ? { [provider]: { remove: true } } : {};
}

/** keyError returns why a typed key can't be saved, or undefined. */
export function keyError(key: string): string | undefined {
  return key === '' ? 'Enter the API key.' : undefined;
}

/**
 * catalogNameError returns why a catalog name can't be saved, or undefined.
 * It follows Grafana's rules for resource names.
 */
export function catalogNameError(name: string): string | undefined {
  if (name === '') {
    return 'Enter a name.';
  }
  if (name.length > MAX_CATALOG_NAME_LENGTH) {
    return `Use at most ${MAX_CATALOG_NAME_LENGTH} characters.`;
  }
  if (!CATALOG_NAME_PATTERN.test(name)) {
    return "Use only letters, digits and '-', '_', '.' or ':'.";
  }
  return RESERVED_CATALOG_NAMES.includes(name) ? `"${name}" is reserved. Choose another name.` : undefined;
}

/**
 * providerNameError returns why a new provider name can't be saved, or
 * undefined. Provider names are DNS labels, because they also key the
 * provider's secure value.
 */
export function providerNameError(name: string, taken: string[]): string | undefined {
  if (name === '') {
    return 'Enter a name.';
  }
  if (!PROVIDER_NAME_PATTERN.test(name)) {
    return "Use 1 to 63 lowercase letters, digits and '-', starting and ending with a letter or digit.";
  }
  return taken.includes(name) ? `A provider named "${name}" already exists.` : undefined;
}

/** publicIDError returns why a model ID or alias can't be served, or undefined. */
export function publicIDError(id: string): string | undefined {
  return id.length <= MAX_PUBLIC_ID_LENGTH && PUBLIC_ID_PATTERN.test(id)
    ? undefined
    : `Use up to ${MAX_PUBLIC_ID_LENGTH} ASCII letters, digits and '.', '_', ':', '/', '@', '+', or '-', starting with a letter or digit.`;
}

/** quickAddError returns why a provider model can't be added under its own ID, or undefined. */
export function quickAddError(spec: Spec, providerModel: string): string | undefined {
  if (providerModel.trim() === '') {
    return "Enter the provider's model ID.";
  }
  const format = publicIDError(providerModel);
  if (format !== undefined) {
    return `Applications request the model by this ID. ${format}`;
  }
  return Object.hasOwn(spec.models, providerModel)
    ? `The catalog already has a model with ID "${providerModel}". Open it to route it here, or give this one another ID.`
    : undefined;
}

/**
 * ModelDraft is the model a writer is editing. An empty name means the
 * display name defaults to the ID.
 */
export interface ModelDraft {
  id: string;
  name: string;
  description: string;
  aliases: string[];
  primary: Target;
  fallback: Target[];
}

/** modelDraft returns the draft of a stored model. */
export function modelDraft(id: string, model: Model): ModelDraft {
  return {
    id,
    name: model.name === id ? '' : model.name,
    description: model.description ?? '',
    aliases: model.aliases ?? [],
    primary: model.primary,
    fallback: model.fallback ?? [],
  };
}

/** modelFromDraft returns the model a draft describes, keeping the stored model's other fields. */
export function modelFromDraft(draft: ModelDraft, stored: Model): Model {
  return {
    ...stored,
    name: draft.name.trim() === '' ? draft.id : draft.name,
    description: draft.description,
    aliases: draft.aliases,
    primary: draft.primary,
    fallback: draft.fallback,
  };
}

/**
 * modelErrors returns what keeps a model draft from being saved: a missing
 * value, an ID or alias outside the Gateway's format, or an ID another model
 * has. Collisions between aliases are the platform's to report.
 */
export function modelErrors(draft: ModelDraft, otherIds: string[], providers?: Spec['providers']): FieldErrors {
  const errors: FieldErrors = {};
  const idFormat = publicIDError(draft.id);
  if (draft.id.trim() === '') {
    errors.id = 'Enter a model ID.';
  } else if (idFormat !== undefined) {
    errors.id = idFormat;
  } else if (otherIds.includes(draft.id)) {
    errors.id = `A model with ID "${draft.id}" already exists.`;
  }
  const badAlias = draft.aliases.find((alias) => publicIDError(alias) !== undefined);
  if (badAlias !== undefined) {
    errors.aliases = `"${badAlias}" can't be an alias. ${publicIDError(badAlias)}`;
  }
  [draft.primary, ...draft.fallback].forEach((target, index) => {
    const field = targetField(index);
    if (target.provider === '') {
      errors[`${field}.provider`] = 'Choose a provider.';
    }
    const type = providers?.[target.provider]?.type;
    if (type === ProviderType.Vertex && target.publisher !== VERTEX_ANTHROPIC) {
      errors[`${field}.publisher`] = 'Choose the Anthropic publisher.';
    }
    const format =
      type === ProviderType.Vertex
        ? vertexModelIDError(target.model)
        : type === ProviderType.Bedrock
          ? bedrockTargetError(target.model)
          : undefined;
    if (target.model.trim() === '') {
      errors[`${field}.model`] = "Enter the provider's model ID.";
    } else if (format) {
      errors[`${field}.model`] = format;
    }
  });
  return errors;
}

/** modelFieldValues returns a draft's text values by field, as modelErrors names them. */
export function modelFieldValues(draft: ModelDraft): Record<string, string> {
  const values: Record<string, string> = { id: draft.id };
  [draft.primary, ...draft.fallback].forEach((target, index) => {
    values[`${targetField(index)}.provider`] = target.provider;
    values[`${targetField(index)}.model`] = target.model;
    values[`${targetField(index)}.publisher`] = target.publisher ?? '';
  });
  return values;
}

/** targetField names a model's primary, at index 0, or one of its fallbacks in field errors. */
export function targetField(index: number): string {
  return index === 0 ? 'primary' : `fallback.${index - 1}`;
}

/** fieldErrors returns the fields that have an error, from a check per field. */
export function fieldErrors(checks: Record<string, string | undefined>): FieldErrors {
  return Object.fromEntries(
    Object.entries(checks).filter((entry): entry is [string, string] => entry[1] !== undefined)
  );
}

/** hasErrors says whether any field has an error. */
export function hasErrors(errors: FieldErrors): boolean {
  return Object.keys(errors).length > 0;
}

/** sameTarget says whether two targets call the same provider model. */
export function sameTarget(a: Target, b: Target): boolean {
  return a.provider === b.provider && a.publisher === b.publisher && a.model === b.model;
}

/**
 * fallbackSuggestions returns the primaries of the catalog's other models
 * that the draft doesn't call yet, as quick fallback choices.
 */
export function fallbackSuggestions(spec: Spec, draft: ModelDraft, previousId?: string): Target[] {
  const suggestions: Target[] = [];
  for (const [id, model] of Object.entries(spec.models)) {
    const target = model.primary;
    const called = [draft.primary, ...draft.fallback, ...suggestions].some((existing) => sameTarget(existing, target));
    if (id !== previousId && !called) {
      suggestions.push(target);
    }
  }
  return suggestions;
}

/** targetLabel describes a target as its model on its provider. */
export function targetLabel(target: Target): string {
  return `${target.publisher ? `${target.publisher}/` : ''}${target.model} on ${target.provider}`;
}
