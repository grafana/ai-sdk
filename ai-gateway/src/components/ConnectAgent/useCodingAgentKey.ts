import { useEffect, useState } from 'react';
import {
  classifyKeyError,
  CodingAgentKey,
  createCodingAgentKey,
  getCodingAgentKey,
  KeyError,
  revokeCodingAgentKey,
} from '../../api/codingAgentKeys';

export type KeyState = { kind: 'loading' | KeyError } | { kind: 'ready'; key: CodingAgentKey | null };
type KeyAction = 'create' | 'revoke';
type KeyFailure = KeyAction | 'create_account_unusable';
type Credential = { kind: 'issued'; token: string; justIssued: boolean } | { kind: 'existing'; token: string };

export function useCodingAgentKey() {
  const [state, setState] = useState<KeyState>({ kind: 'loading' });
  const [revision, setRevision] = useState(0);
  const [credential, setCredential] = useState<Credential>();
  const [pending, setPending] = useState<KeyAction>();
  const [failure, setFailure] = useState<KeyFailure>();

  function applyError(kind: KeyError) {
    setState({ kind });
    if (kind === 'denied') {
      setCredential(undefined);
    } else if (kind === 'unsupported' || kind === 'account_unusable') {
      setCredential((current) => (current?.kind === 'existing' ? current : undefined));
    }
  }

  useEffect(() => {
    let current = true;
    getCodingAgentKey().then(
      (key) => {
        if (current) {
          setState({ kind: 'ready', key });
          if (!key) {
            setCredential((value) => (value?.kind === 'issued' ? undefined : value));
          }
        }
      },
      (error) => {
        if (current) {
          applyError(classifyKeyError(error));
        }
      }
    );
    return () => {
      current = false;
    };
  }, [revision]);

  function refresh() {
    setState({ kind: 'loading' });
    setRevision((value) => value + 1);
  }

  function retry() {
    setCredential((value) => (value?.kind === 'issued' ? { ...value, justIssued: false } : value));
    refresh();
  }

  async function change(action: KeyAction) {
    setPending(action);
    setFailure(undefined);
    if (action === 'create') {
      setCredential(undefined);
    }
    try {
      if (action === 'create') {
        setCredential({ kind: 'issued', token: await createCodingAgentKey(), justIssued: true });
      } else {
        await revokeCodingAgentKey();
        setCredential((current) => (current?.kind === 'issued' ? undefined : current));
      }
      refresh();
    } catch (error) {
      const kind = classifyKeyError(error);
      if (action === 'create' && kind === 'account_unusable') {
        setFailure('create_account_unusable');
      } else if (kind === 'unavailable') {
        setFailure(action);
        refresh();
      } else {
        applyError(kind);
      }
    } finally {
      setPending(undefined);
    }
  }

  const initialLoading = revision === 0 && state.kind === 'loading';
  return { state, initialLoading, credential, setCredential, pending, failure, retry, change };
}
