import { createServer } from 'node:http';

const oid = 'oauth2.googleapis.com';
const vertex = 'aiplatform.googleapis.com';
const issuer = /^e2e-saved-vertex-(first|rotated|picker|picker-refused)@example\.invalid$/;
const bearer = 'synthetic-e2e-vertex-';
const json = (res, status, body) =>
  res.writeHead(status, { 'Content-Type': 'application/json' }).end(JSON.stringify(body));

createServer(async (req, res) => {
  if (req.headers.host === oid && req.method === 'POST' && req.url === '/token') {
    try {
      const chunks = [];
      for await (const chunk of req) {
        chunks.push(chunk);
      }
      const form = new URLSearchParams(Buffer.concat(chunks).toString());
      const claims = JSON.parse(Buffer.from(form.get('assertion').split('.')[1], 'base64url').toString());
      const account = issuer.exec(claims.iss);
      if (
        account &&
        claims.aud === 'https://oauth2.googleapis.com/token' &&
        claims.scope === 'https://www.googleapis.com/auth/cloud-platform'
      ) {
        return json(res, 200, { access_token: bearer + account[1], token_type: 'Bearer', expires_in: 3600 });
      }
    } catch {
      return json(res, 401, { error: 'invalid_grant' });
    }
    return json(res, 401, { error: 'invalid_grant' });
  }
  const isPublisherList =
    req.headers.host === vertex &&
    req.method === 'GET' &&
    req.url === '/v1beta1/publishers/anthropic/models?pageSize=100' &&
    !req.headers['x-goog-user-project'];
  if (
    req.headers.host === vertex &&
    !isPublisherList &&
    req.headers.authorization?.startsWith('Bearer ' + bearer + 'picker')
  ) {
    console.error('unexpected model request by the Vertex picker test');
    return json(res, 400, { error: 'expected publisher listing only' });
  }
  if (isPublisherList) {
    if (req.headers.authorization === 'Bearer ' + bearer + 'first') {
      return json(res, 200, {
        publisherModels: [{ name: 'publishers/anthropic/models/claude-sonnet-4-6', versionId: '1' }],
      });
    }
    if (req.headers.authorization === 'Bearer ' + bearer + 'picker') {
      return json(res, 200, {
        publisherModels: [
          { name: 'publishers/anthropic/models/claude-opus-4-6', versionId: '1' },
          { name: 'publishers/anthropic/models/claude-test-future', versionId: '42' },
        ],
      });
    }
    return json(res, 403, { error: { message: 'synthetic listing refusal' } });
  }
  if (
    req.headers.host === vertex &&
    req.method === 'POST' &&
    req.url ===
      '/v1/projects/e2e-saved-project/locations/global/publishers/anthropic/models/claude-sonnet-4-6:rawPredict' &&
    req.headers.authorization === 'Bearer ' + bearer + 'first'
  ) {
    try {
      const chunks = [];
      for await (const chunk of req) {
        chunks.push(chunk);
      }
      const body = JSON.parse(Buffer.concat(chunks).toString());
      if (body.anthropic_version === 'vertex-2023-10-16' && body.model === undefined && body.messages?.length > 0) {
        return json(res, 200, {
          id: 'msg_e2e_vertex',
          type: 'message',
          role: 'assistant',
          model: 'claude-sonnet-4-6',
          content: [{ type: 'text', text: 'Invoked discovered Claude Sonnet 4.6' }],
          stop_reason: 'end_turn',
          stop_sequence: null,
          usage: { input_tokens: 1, output_tokens: 1 },
        });
      }
    } catch {
      return json(res, 400, { error: 'invalid inference body' });
    }
  }
  return json(res, 404, { error: 'unexpected fixture route' });
}).listen(8080, '0.0.0.0');
