import { createServer } from 'node:http';

const oid = 'oauth2.googleapis.com';
const vertex = 'aiplatform.googleapis.com';
const issuer = /^e2e-saved-vertex-(first|rotated)@example\.invalid$/;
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
      /* Return only the fixed fixture error below. */
    }
    return json(res, 401, { error: 'invalid_grant' });
  }
  if (
    req.headers.host === vertex &&
    req.method === 'GET' &&
    req.url === '/v1beta1/publishers/anthropic/models?pageSize=100' &&
    !req.headers['x-goog-user-project']
  ) {
    if (req.headers.authorization === 'Bearer ' + bearer + 'first') {
      return json(res, 200, {
        publisherModels: [{ name: 'publishers/anthropic/models/claude-sonnet-4-6', versionId: '1' }],
      });
    }
    return json(res, 403, { error: { message: 'synthetic listing refusal' } });
  }
  return json(res, 404, { error: 'unexpected fixture route' });
}).listen(8080, '0.0.0.0');
