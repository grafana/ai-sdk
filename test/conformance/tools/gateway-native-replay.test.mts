import assert from "node:assert/strict";
import { createPrivateKey, X509Certificate } from "node:crypto";
import { test } from "node:test";
import { checkBedrockRequest, localGatewayCertificate, redactReplaySecrets } from "./gateway-native-replay.mts";

test("native replay generates an in-memory key and certificate for the approved hosts", () => {
  const hosts = ["oauth2.googleapis.com", "us-east5-aiplatform.googleapis.com"];
  const pair = localGatewayCertificate(hosts);
  const certificate = new X509Certificate(pair.cert);
  assert.ok(hosts.every(host => certificate.checkHost(host)), "certificate is missing an approved host");
  assert.equal(certificate.checkHost("api.openai.com"), undefined);
  assert.ok(certificate.checkPrivateKey(createPrivateKey(pair.key)), "certificate does not match the generated key");
});

test("Bedrock replay requires the regional SigV4 scope and fixture session token", () => {
  const credentials = {
    AWS_ACCESS_KEY_ID: "fixture-id", AWS_SECRET_ACCESS_KEY: "fixture-secret",
    AWS_SESSION_TOKEN: "fixture-session", AWS_EC2_METADATA_DISABLED: "true",
  };
  const headers = {
    host: "bedrock-runtime.us-east-2.amazonaws.com",
    authorization: `AWS4-HMAC-SHA256 Credential=${credentials.AWS_ACCESS_KEY_ID}/20261207/us-east-2/bedrock/aws4_request, SignedHeaders=host;x-amz-date;x-amz-security-token, Signature=57fe2995d5521be11820c754711ecdb7dbf7957107de1ef326832188e506ab04`,
    "x-amz-date": "20261207T120000Z",
    "x-amz-security-token": credentials.AWS_SESSION_TOKEN,
  };
  const request = { headers, url: "/model/m/converse", method: "POST" };
  const body = Buffer.from("{}");
  checkBedrockRequest(request, body, credentials);
  assert.throws(() => checkBedrockRequest(request, Buffer.from('{"changed":true}'), credentials), /Bedrock replay expected/);
  for (const [date, signedHeaders, signature] of [
    ["20261207bad", "host;x-amz-date;x-amz-security-token", "c555d1f40fd4cb529d9b6698d9c1170a92d36f7f828200b229f5533371347610"],
    ["20261207T120000Z", "x-amz-security-token;host;x-amz-date", "1753aaf2bba747cefd6b142384ddc0dd446b99ec3e444bae046626b6faf7d17f"],
    ["20261207T120000Z", "host;host;x-amz-date;x-amz-security-token", "e07adffa6c0fd197f92613999cb6db67abd75d99d67136611c5ac324b8210a26"],
  ]) {
    const authorization = headers.authorization.replace(/SignedHeaders=.*$/, `SignedHeaders=${signedHeaders}, Signature=${signature}`);
    assert.throws(() => checkBedrockRequest({ ...request, headers: { ...headers, authorization, "x-amz-date": date } }, body, credentials), /Bedrock replay expected/);
  }
  for (const change of [
    { host: "bedrock.us-east-2.amazonaws.com" },
    { authorization: `Bearer ${credentials.AWS_SESSION_TOKEN}` },
    { authorization: headers.authorization.replace("/us-east-2/", "/us-east-1/") },
    { authorization: headers.authorization.replace("/bedrock/", "/bedrock-mantle/") },
    { authorization: headers.authorization.replace(";x-amz-security-token", "") },
    { "x-amz-security-token": undefined },
  ]) {
    assert.throws(() => checkBedrockRequest({ ...request, headers: { ...headers, ...change } }, body, credentials), /Bedrock replay expected/);
  }
});

test("unissued stack tokens leave rejected provider diagnostics valid", () => {
  const rejected = JSON.stringify({ token: "", error: "provider rejected" });
  assert.deepEqual(JSON.parse(redactReplaySecrets(rejected, ["", "provider rejected"])), { token: "", error: "<redacted>" });
});
