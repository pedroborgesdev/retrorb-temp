import { describe, expect, it } from 'vitest';
import { thumbUrl } from './imageProxy';

describe('thumbUrl', () => {
  it('constrói URL de miniatura /api/image com parâmetro w e rejeita URLs inseguras', () => {
    const out = thumbUrl('https://images.launchbox-app.com/sample-cover.jpg', 360);
    expect(out).not.toBeNull();
    expect(out!).toContain('/api/image?');
    expect(out!).toContain('url=https%3A%2F%2Fimages.launchbox-app.com%2Fsample-cover.jpg');
    expect(out!).toContain('w=360');

    expect(thumbUrl('javascript:alert(1)', 360)).toBeNull();
    expect(thumbUrl(null, 360)).toBeNull();
    expect(thumbUrl('https://images.launchbox-app.com/sample-cover.jpg', 0)).toBe(
      'https://images.launchbox-app.com/sample-cover.jpg',
    );
  });
});
