import assert from 'node:assert/strict';
import test from 'node:test';
import { createOpenAICompatible } from '@ai-sdk/openai-compatible';
import type { LanguageModelV4FilePart } from '@ai-sdk/provider';
import { convertToModelMessages, generateText } from 'ai';

function captureRequest() {
  const requests: unknown[] = [];
  const model = createOpenAICompatible({
    name: 'test',
    baseURL: 'https://provider.invalid/v1',
    fetch: async (_url, init) => {
      assert.equal(typeof init?.body, 'string');
      requests.push(JSON.parse(init?.body as string));
      return Response.json({
        id: 'test',
        model: 'test-model',
        choices: [{ message: { role: 'assistant', content: 'ok' }, finish_reason: 'stop' }],
      });
    },
  }).chatModel('test-model');
  return { model, requests };
}

test('pinned UI-to-Chat path inlines ordinary base64 but mislabels a percent data URL', async () => {
  const { model, requests } = captureRequest();
  const messages = await convertToModelMessages([{
    role: 'user',
    parts: [
      { type: 'file', mediaType: 'application/pdf', url: 'data:application/pdf;base64,JVBERi0xLjQ=' },
      { type: 'file', mediaType: 'text/plain', url: 'data:text/plain,SGVsbG8=' },
    ],
  }]);
  await generateText({ model, messages, maxRetries: 0 });
  assert.deepEqual(requests, [{
    model: 'test-model',
    messages: [{
      role: 'user',
      content: [
        { type: 'file', file: { filename: 'document.pdf', file_data: 'data:application/pdf;base64,JVBERi0xLjQ=' } },
        { type: 'text', text: 'Hello' },
      ],
    }],
  }]);
});

test('pinned incomplete image data URLs differ between direct Chat and UI conversion', async () => {
  for (const mediaType of ['image', 'image/*']) {
    const literal = `data:${mediaType},iVBORw0KGgo=`;
    const escaped = `data:${mediaType},%89PNG%0D%0A%1A%0A`;
    const direct = captureRequest();
    const content: LanguageModelV4FilePart[] = [literal, escaped].map(url => ({
      type: 'file',
      mediaType,
      data: { type: 'url', url: new URL(url) },
    }));
    await direct.model.doGenerate({ prompt: [{ role: 'user', content }] });
    assert.deepEqual(direct.requests, [{
      model: 'test-model',
      messages: [{ role: 'user', content: [literal, escaped].map(url => ({ type: 'image_url', image_url: { url } })) }],
    }]);

    const { model, requests } = captureRequest();
    const generate = async (url: string) => generateText({
      model,
      maxRetries: 0,
      messages: await convertToModelMessages([{ role: 'user', parts: [{ type: 'file', mediaType, url }] }]),
    });
    await generate(literal);
    await assert.rejects(() => generate(escaped), { name: 'InvalidCharacterError' });
    assert.deepEqual(requests, [{
      model: 'test-model',
      messages: [{
        role: 'user',
        content: [{ type: 'image_url', image_url: { url: 'data:image/png;base64,iVBORw0KGgo=' } }],
      }],
    }]);
  }
});

test('pinned Chat adapter forwards explicit image URL arms unchanged', async () => {
  const { model, requests } = captureRequest();
  const urls = ['data:image/svg+xml;charset=utf-8,%3Csvg%3E', 'https://cdn.example.com/image.png?value=%2b'];
  const content: LanguageModelV4FilePart[] = urls.map(value => ({
    type: 'file',
    mediaType: 'image',
    data: { type: 'url', url: new URL(value) },
  }));
  await model.doGenerate({ prompt: [{ role: 'user', content }] });
  assert.deepEqual(requests, [{
    model: 'test-model',
    messages: [{ role: 'user', content: urls.map(url => ({ type: 'image_url', image_url: { url } })) }],
  }]);
});
