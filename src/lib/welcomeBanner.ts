import { t } from '../i18n/emulation';

export interface WelcomeBannerPayload {
  pngDataUrl: string;
  viewportAspect: number;
}

const BANNER_WIDTH = 760;
const BANNER_HEIGHT = 132;

function loadImage(src: string): Promise<HTMLImageElement | null> {
  return new Promise((resolve) => {
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.onload = () => resolve(img);
    img.onerror = () => resolve(null);
    img.src = src;
  });
}

function drawRoundedRectPath(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number,
) {
  const radius = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + radius, y);
  ctx.lineTo(x + w - radius, y);
  ctx.quadraticCurveTo(x + w, y, x + w, y + radius);
  ctx.lineTo(x + w, y + h - radius);
  ctx.quadraticCurveTo(x + w, y + h, x + w - radius, y + h);
  ctx.lineTo(x + radius, y + h);
  ctx.quadraticCurveTo(x, y + h, x, y + h - radius);
  ctx.lineTo(x, y + radius);
  ctx.quadraticCurveTo(x, y, x + radius, y);
  ctx.closePath();
}

function ellipsizeText(ctx: CanvasRenderingContext2D, text: string, maxWidth: number): string {
  const clean = text.trim() || t('welcomeBanner.defaultTitle');
  if (ctx.measureText(clean).width <= maxWidth) {
    return clean;
  }
  const ellipsis = '…';
  let lo = 0;
  let hi = clean.length;
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2);
    const cand = clean.slice(0, mid).trimEnd() + ellipsis;
    if (ctx.measureText(cand).width <= maxWidth) {
      lo = mid;
    } else {
      hi = mid - 1;
    }
  }
  return clean.slice(0, Math.max(1, lo)).trimEnd() + ellipsis;
}

/**
 * Renders an RGBA toast banner containing the Retrorb logo on the left,
 * the game title, and the localized Retrorb welcome subtitle to be
 * displayed natively inside RetroArch via GPU overlay.
 */
export async function renderGameWelcomeBannerPNG(gameTitle: string): Promise<WelcomeBannerPayload | null> {
  if (typeof document === 'undefined' || typeof window === 'undefined') {
    return null;
  }
  const canvas = document.createElement('canvas');
  canvas.width = BANNER_WIDTH;
  canvas.height = BANNER_HEIGHT;
  const ctx = canvas.getContext('2d');
  if (!ctx) {
    return null;
  }

  const base = import.meta.env.BASE_URL || '/';
  const iconSrc = `${base}icons/retrorb-128.png`;
  const [logo] = await Promise.all([
    loadImage(iconSrc),
    Promise.race([
      document.fonts?.ready ?? Promise.resolve(),
      new Promise((resolve) => setTimeout(resolve, 150)),
    ]),
  ]);

  ctx.clearRect(0, 0, BANNER_WIDTH, BANNER_HEIGHT);

  // Outer dark translucent glass pill card
  const pad = 4;
  const cardW = BANNER_WIDTH - pad * 2;
  const cardH = BANNER_HEIGHT - pad * 2;
  drawRoundedRectPath(ctx, pad, pad, cardW, cardH, 22);
  ctx.fillStyle = 'rgba(15, 17, 23, 0.92)';
  ctx.fill();

  // Warm subtle top gradient wash + border hairline
  const grad = ctx.createLinearGradient(pad, pad, pad + cardW, pad + cardH);
  grad.addColorStop(0, 'rgba(249, 115, 22, 0.14)');
  grad.addColorStop(0.45, 'rgba(249, 115, 22, 0.03)');
  grad.addColorStop(1, 'rgba(255, 255, 255, 0.02)');
  drawRoundedRectPath(ctx, pad, pad, cardW, cardH, 22);
  ctx.fillStyle = grad;
  ctx.fill();

  ctx.lineWidth = 2;
  ctx.strokeStyle = 'rgba(255, 255, 255, 0.14)';
  ctx.stroke();

  // Subtle orange left accent bar inside the card
  ctx.save();
  drawRoundedRectPath(ctx, pad, pad, cardW, cardH, 22);
  ctx.clip();
  ctx.fillStyle = '#F97316';
  ctx.fillRect(pad, pad, 5, cardH);
  ctx.restore();

  // Logo badge on the left
  const badgeX = 24;
  const badgeSize = 84;
  const badgeY = (BANNER_HEIGHT - badgeSize) / 2;
  drawRoundedRectPath(ctx, badgeX, badgeY, badgeSize, badgeSize, 18);
  ctx.fillStyle = 'rgba(255, 255, 255, 0.06)';
  ctx.fill();
  ctx.lineWidth = 1.5;
  ctx.strokeStyle = 'rgba(255, 255, 255, 0.10)';
  ctx.stroke();

  if (logo) {
    const logoSize = 68;
    const logoX = badgeX + (badgeSize - logoSize) / 2;
    const logoY = badgeY + (badgeSize - logoSize) / 2;
    ctx.drawImage(logo, logoX, logoY, logoSize, logoSize);
  }

  // Right text stack: game title + subtitle
  const textX = badgeX + badgeSize + 20;
  const maxTextW = BANNER_WIDTH - textX - 28;

  ctx.textBaseline = 'middle';
  ctx.font = '700 28px "Space Grotesk", system-ui, -apple-system, sans-serif';
  ctx.fillStyle = '#F8FAFC';
  const titleLine = ellipsizeText(ctx, gameTitle, maxTextW);
  ctx.fillText(titleLine, textX, 46);

  const subtitle = t('welcomeBanner.subtitle');
  const brandMatch = /^(.*?)(Retrorb!?)(.*)$/.exec(subtitle);
  if (brandMatch) {
    const [, prefix, brand, suffix] = brandMatch;
    ctx.font = '500 19px "Plus Jakarta Sans", system-ui, -apple-system, sans-serif';
    const prefixWidth = ctx.measureText(prefix).width;
    ctx.fillStyle = '#CBD5E1';
    ctx.fillText(prefix, textX, 86);

    ctx.font = '700 19px "Plus Jakarta Sans", system-ui, -apple-system, sans-serif';
    const brandWidth = ctx.measureText(brand).width;
    ctx.fillStyle = '#FB923C';
    ctx.fillText(brand, textX + prefixWidth, 86);

    if (suffix) {
      ctx.font = '500 19px "Plus Jakarta Sans", system-ui, -apple-system, sans-serif';
      ctx.fillStyle = '#CBD5E1';
      ctx.fillText(suffix, textX + prefixWidth + brandWidth, 86);
    }
  } else {
    ctx.font = '500 19px "Plus Jakarta Sans", system-ui, -apple-system, sans-serif';
    ctx.fillStyle = '#CBD5E1';
    ctx.fillText(subtitle, textX, 86);
  }

  const screenW = window.screen?.width || window.innerWidth || 1920;
  const screenH = window.screen?.height || window.innerHeight || 1080;
  const viewportAspect = screenH > 0 ? screenW / screenH : 16 / 9;

  return {
    pngDataUrl: canvas.toDataURL('image/png'),
    viewportAspect,
  };
}
