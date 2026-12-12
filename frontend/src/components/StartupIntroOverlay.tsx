import React, { useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';

interface StartupIntroOverlayProps {
  open: boolean;
  onFinish: () => void;
}

/** 默认单线手写 "Welcome" 路径（仅保留默认 Welcome，不含自定义文本/外链汉字库） */
const WELCOME_ORIGINAL_W =
  'M 0,30 C 14,0 32,2 34,34 C 36,74 34,110 48,110 C 64,110 78,48 90,32 C 96,24 100,36 100,52 C 100,82 102,110 118,110 C 138,110 158,52 174,10';

const WELCOME_ORIGINAL_ELCOME =
  'M 176,84 C 202,78 224,64 224,50 C 224,38 206,38 194,50 C 180,64 180,102 204,104 C 226,106 254,74 276,26 C 286,4 274,-6 264,8 C 250,28 244,78 254,100 C 262,112 284,102 302,78 C 318,56 340,40 354,46 C 338,36 310,54 306,80 C 302,102 324,110 350,96 C 368,86 382,62 394,52 C 410,40 432,44 434,68 C 436,92 414,110 392,102 C 374,94 376,60 396,48 C 414,38 434,56 444,58 C 454,60 460,54 464,58 C 464,74 460,102 460,102 C 466,80 482,48 496,48 C 508,48 506,80 504,102 C 512,78 528,48 542,48 C 554,48 550,84 554,100 C 558,110 578,100 596,84 C 620,74 644,60 644,48 C 644,38 626,38 614,50 C 600,64 600,102 626,104 C 648,106 670,90 692,72';

const STAR_PATH_D =
  'M 0,-96 C 6,-26 26,-6 96,0 C 26,6 6,26 0,96 C -6,26 -26,6 -96,0 C -26,-6 -6,-26 0,-96 Z';

const RIPPLE_INDICES = [0, 1, 2, 3, 4, 5, 6, 7];

function easeApple(t: number): number {
  return 1 - Math.pow(1 - t, 3.2);
}

function safePathLength(el: SVGPathElement): number {
  return typeof el.getTotalLength === 'function' ? el.getTotalLength() : 0;
}

/**
 * 默认 Welcome 开屏启动动画：
 * 1) Apple Hello 单线手写彩虹 "Welcome" + 笔尖柔光；
 * 2) Gemini 四芒星三段式演绎（四色弧边描边 -> 实心渐变星绽放 -> 8 层星环隧道穿梭 + 流光）；
 * 3) 平滑淡出进入工作台；按 Esc 或双击可立即跳过。
 */
export function StartupIntroOverlay({
  open,
  onFinish,
}: StartupIntroOverlayProps): React.ReactPortal | null {
  const overlayRef = useRef<HTMLDivElement | null>(null);
  const warpFlashRef = useRef<HTMLDivElement | null>(null);
  const welcomeWrapRef = useRef<HTMLDivElement | null>(null);
  const strokesStageRef = useRef<SVGGElement | null>(null);
  const rainbowGradRef = useRef<SVGLinearGradientElement | null>(null);
  const penTipRef = useRef<SVGCircleElement | null>(null);
  const pathWRef = useRef<SVGPathElement | null>(null);
  const pathElcomeRef = useRef<SVGPathElement | null>(null);

  const starWrapRef = useRef<HTMLDivElement | null>(null);
  const starArcsRef = useRef<SVGGElement | null>(null);
  const starCoreRef = useRef<SVGPathElement | null>(null);
  const starSolidRef = useRef<SVGGElement | null>(null);
  const starRipplesRef = useRef<SVGGElement | null>(null);

  const onFinishRef = useRef(onFinish);
  onFinishRef.current = onFinish;
  const finishedRef = useRef(false);
  const skipNowRef = useRef<() => void>(() => {});

  useEffect(() => {
    if (!open) {
      finishedRef.current = false;
      skipNowRef.current = () => {};
      return;
    }
    finishedRef.current = false;

    const overlay = overlayRef.current;
    const warpFlash = warpFlashRef.current;
    const welcomeWrap = welcomeWrapRef.current;
    const strokesStage = strokesStageRef.current;
    const rainbowGrad = rainbowGradRef.current;
    const penTip = penTipRef.current;
    const pathW = pathWRef.current;
    const pathElcome = pathElcomeRef.current;
    const starWrap = starWrapRef.current;
    const starArcsGroup = starArcsRef.current;
    const starCore = starCoreRef.current;
    const starSolid = starSolidRef.current;
    const starRipplesGroup = starRipplesRef.current;

    if (
      !overlay ||
      !warpFlash ||
      !welcomeWrap ||
      !strokesStage ||
      !rainbowGrad ||
      !penTip ||
      !pathW ||
      !pathElcome ||
      !starWrap ||
      !starArcsGroup ||
      !starCore ||
      !starSolid ||
      !starRipplesGroup
    ) {
      return;
    }

    let timers: number[] = [];
    let rafIds: number[] = [];
    let fadingOut = false;
    let disposed = false;

    const clearAllScheduled = () => {
      timers.forEach((id) => window.clearTimeout(id));
      rafIds.forEach((id) => window.cancelAnimationFrame(id));
      timers = [];
      rafIds = [];
    };

    const schedule = (fn: () => void, delay: number) => {
      const id = window.setTimeout(() => {
        if (!disposed) fn();
      }, delay);
      timers.push(id);
      return id;
    };

    const emitFinishOnce = () => {
      if (finishedRef.current || disposed) return;
      finishedRef.current = true;
      clearAllScheduled();
      onFinishRef.current();
    };
    skipNowRef.current = emitFinishOnce;

    const finishBoot = () => {
      if (fadingOut || finishedRef.current || disposed) return;
      fadingOut = true;
      clearAllScheduled();
      overlay.classList.add('fade-out');
      schedule(() => {
        emitFinishOnce();
      }, 1050);
    };

    const animatePathWithTip = (
      pathEl: SVGPathElement,
      durationMs: number,
      showTip: boolean,
      onDone?: () => void,
    ) => {
      const len = safePathLength(pathEl);
      if (len <= 0.1) {
        pathEl.style.strokeDasharray = 'none';
        pathEl.style.strokeDashoffset = '0';
        onDone?.();
        return;
      }
      pathEl.style.strokeDasharray = `${len}`;
      pathEl.style.strokeDashoffset = `${len}`;
      const start = performance.now();

      const frame = (now: number) => {
        if (disposed) return;
        const raw = Math.min((now - start) / durationMs, 1);
        const eased = easeApple(raw);
        const drawn = len * eased;
        pathEl.style.strokeDashoffset = `${len - drawn}`;

        if (showTip && typeof pathEl.getPointAtLength === 'function') {
          const pt = pathEl.getPointAtLength(drawn);
          const ctm = typeof pathEl.getCTM === 'function' ? pathEl.getCTM() : null;
          const rootSvg = strokesStage.ownerSVGElement;
          const rootCtm = rootSvg && typeof rootSvg.getCTM === 'function' ? rootSvg.getCTM() : null;
          if (ctm && rootCtm) {
            try {
              const rel = rootCtm.inverse().multiply(ctm);
              const sx = pt.x * rel.a + pt.y * rel.c + rel.e;
              const sy = pt.x * rel.b + pt.y * rel.d + rel.f;
              penTip.setAttribute('cx', sx.toFixed(1));
              penTip.setAttribute('cy', sy.toFixed(1));
            } catch {
              penTip.setAttribute('cx', pt.x.toFixed(1));
              penTip.setAttribute('cy', pt.y.toFixed(1));
            }
          } else {
            penTip.setAttribute('cx', pt.x.toFixed(1));
            penTip.setAttribute('cy', pt.y.toFixed(1));
          }
          penTip.setAttribute(
            'opacity',
            raw < 0.94 ? '0.95' : `${Math.max(0, (1 - raw) * 16)}`,
          );
        }

        if (raw < 1) {
          rafIds.push(window.requestAnimationFrame(frame));
        } else {
          onDone?.();
        }
      };

      rafIds.push(window.requestAnimationFrame(frame));
    };

    const playStrokeSequence = (pathList: SVGPathElement[], totalDurationMs: number) => {
      if (!pathList.length) return;
      const lengths = pathList.map((p) => Math.max(safePathLength(p), 12));
      const sumLen = lengths.reduce((a, b) => a + b, 0);

      let idx = 0;
      const next = () => {
        if (disposed) return;
        if (idx >= pathList.length) {
          penTip.setAttribute('opacity', '0');
          return;
        }
        const el = pathList[idx];
        const share = lengths[idx] / sumLen;
        const dur = Math.max(55, Math.min(2350, totalDurationMs * share));
        idx++;
        animatePathWithTip(el, dur, true, next);
      };
      next();
    };

    // 尊重系统减少动态效果偏好：开启 prefers-reduced-motion 时直接跳过启动动画
    if (
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      emitFinishOnce();
      return;
    }

    // 重置状态
    overlay.classList.remove('fade-out');
    welcomeWrap.classList.remove('exit');
    penTip.setAttribute('opacity', '0');
    starWrap.classList.remove('active');
    starCore.classList.remove('show');
    starSolid.classList.remove('bloom', 'warp-through');
    warpFlash.classList.remove('flash');

    const starArcs = Array.from(starArcsGroup.querySelectorAll<SVGPathElement>('.boot-star-arc'));
    starArcs.forEach((arc) => {
      const len = safePathLength(arc);
      arc.style.opacity = '1';
      arc.style.transition = 'none';
      arc.style.strokeDasharray = `${len}`;
      arc.style.strokeDashoffset = `${len}`;
    });

    const ripples = Array.from(
      starRipplesGroup.querySelectorAll<SVGPathElement>('.boot-star-ripple'),
    );
    ripples.forEach((ring) => ring.classList.remove('expand'));

    // 居中并缩放默认 "Welcome" 路径到 900x220 画布
    const pathEls = [pathW, pathElcome];
    const bbox =
      typeof strokesStage.getBBox === 'function'
        ? strokesStage.getBBox()
        : { x: 0, y: 0, width: 692, height: 112 };
    const targetMaxW = 780;
    const targetMaxH = 148;
    const scale = Math.min(
      1,
      targetMaxW / Math.max(bbox.width, 1),
      targetMaxH / Math.max(bbox.height, 1),
    );
    const scaledW = bbox.width * scale;
    const scaledH = bbox.height * scale;
    const tx = (900 - scaledW) / 2 - bbox.x * scale;
    const ty = (220 - scaledH) / 2 - bbox.y * scale;
    strokesStage.setAttribute(
      'transform',
      `translate(${tx.toFixed(1)}, ${ty.toFixed(1)}) scale(${scale.toFixed(4)})`,
    );

    rainbowGrad.setAttribute('x1', `${bbox.x.toFixed(1)}`);
    rainbowGrad.setAttribute('x2', `${(bbox.x + Math.max(bbox.width, 100)).toFixed(1)}`);

    const compensatedStrokeW = Math.min(11, 7.5 / Math.max(scale, 0.55));
    pathEls.forEach((p) => {
      const len = safePathLength(p);
      p.style.strokeWidth = `${compensatedStrokeW.toFixed(2)}px`;
      p.style.strokeDasharray = `${len}`;
      p.style.strokeDashoffset = `${len}`;
    });

    // 0.25s：单线手写 "Welcome"
    const writeDuration = 3100;
    schedule(() => {
      playStrokeSequence(pathEls, writeDuration);
    }, 250);

    const exitAt = 250 + writeDuration + 650;

    // 欢迎语轻微上浮并淡出
    schedule(() => {
      welcomeWrap.classList.add('exit');
    }, exitAt);

    // 四芒星阶段 A — 四色弧边描边 + 中心光核
    schedule(() => {
      starWrap.classList.add('active');
      starArcs.forEach((arc, idx) => {
        schedule(() => {
          animatePathWithTip(arc, 580, false);
        }, idx * 45);
      });
      schedule(() => {
        starCore.classList.add('show');
      }, 160);
    }, exitAt + 500);

    // 四芒星阶段 B — 实心四色渐变星绽放
    schedule(() => {
      starSolid.classList.add('bloom');
      starArcs.forEach((arc) => {
        arc.style.transition = 'opacity 0.35s ease';
        arc.style.opacity = '0';
      });
      starCore.classList.remove('show');
    }, exitAt + 1150);

    // 四芒星阶段 C — 8 层星环隧道穿梭 + 流光
    schedule(() => {
      starSolid.classList.add('warp-through');
      ripples.forEach((ring, i) => {
        schedule(() => {
          ring.classList.add('expand');
        }, i * 115);
      });
      schedule(() => {
        warpFlash.classList.add('flash');
      }, 980);
    }, exitAt + 1950);

    // 穿行 1.65s 后淡出黑幕进入工作台
    schedule(() => {
      finishBoot();
    }, exitAt + 3600);

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        finishBoot();
      }
    };
    const onDblClick = () => {
      finishBoot();
    };

    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('dblclick', onDblClick);

    return () => {
      disposed = true;
      clearAllScheduled();
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('dblclick', onDblClick);
    };
  }, [open]);

  if (!open || typeof document === 'undefined') return null;

  return createPortal(
    <div
      ref={overlayRef}
      data-testid="startup-intro-overlay"
      role="presentation"
      aria-label="Welcome animation"
      className="boot-overlay"
    >
      <div ref={warpFlashRef} className="boot-warp-flash" />
      <div className="boot-stage-center">
        {/* 第一幕：默认单线手写 Welcome */}
        <div ref={welcomeWrapRef} className="boot-welcome-wrap">
          <svg
            className="boot-welcome-svg"
            viewBox="0 0 900 220"
            xmlns="http://www.w3.org/2000/svg"
          >
            <defs>
              <linearGradient
                ref={rainbowGradRef}
                id="boot-rainbow-stroke"
                gradientUnits="userSpaceOnUse"
                x1="80"
                y1="0"
                x2="820"
                y2="0"
              >
                <stop offset="0%" stopColor="#38BDF8" />
                <stop offset="28%" stopColor="#818CF8" />
                <stop offset="56%" stopColor="#EC4899" />
                <stop offset="80%" stopColor="#FB923C" />
                <stop offset="100%" stopColor="#34D399" />
              </linearGradient>

              <radialGradient id="boot-pen-tip-glow" cx="50%" cy="50%" r="50%">
                <stop offset="0%" stopColor="#FFFFFF" stopOpacity="1" />
                <stop offset="45%" stopColor="#E0F2FE" stopOpacity="0.72" />
                <stop offset="100%" stopColor="#38BDF8" stopOpacity="0" />
              </radialGradient>
            </defs>

            <g ref={strokesStageRef}>
              <path ref={pathWRef} className="boot-cursive-stroke" d={WELCOME_ORIGINAL_W} />
              <path
                ref={pathElcomeRef}
                className="boot-cursive-stroke"
                d={WELCOME_ORIGINAL_ELCOME}
              />
            </g>

            <circle ref={penTipRef} r="11" fill="url(#boot-pen-tip-glow)" opacity="0" />
          </svg>
        </div>

        {/* 第二幕：四芒星三段式演绎 */}
        <div ref={starWrapRef} className="boot-star-wrap">
          <svg
            className="boot-star-svg"
            viewBox="-150 -150 300 300"
            xmlns="http://www.w3.org/2000/svg"
          >
            <defs>
              <linearGradient id="boot-arc-tr" x1="0%" y1="0%" x2="100%" y2="100%">
                <stop offset="0%" stopColor="#F43F5E" />
                <stop offset="100%" stopColor="#38BDF8" />
              </linearGradient>
              <linearGradient id="boot-arc-br" x1="100%" y1="0%" x2="0%" y2="100%">
                <stop offset="0%" stopColor="#38BDF8" />
                <stop offset="100%" stopColor="#22C55E" />
              </linearGradient>
              <linearGradient id="boot-arc-bl" x1="100%" y1="100%" x2="0%" y2="0%">
                <stop offset="0%" stopColor="#22C55E" />
                <stop offset="100%" stopColor="#FACC15" />
              </linearGradient>
              <linearGradient id="boot-arc-tl" x1="0%" y1="100%" x2="100%" y2="0%">
                <stop offset="0%" stopColor="#FACC15" />
                <stop offset="100%" stopColor="#F43F5E" />
              </linearGradient>

              <linearGradient id="boot-star-fill-base" x1="12%" y1="12%" x2="88%" y2="88%">
                <stop offset="0%" stopColor="#FACC15" />
                <stop offset="32%" stopColor="#FB7185" />
                <stop offset="66%" stopColor="#38BDF8" />
                <stop offset="100%" stopColor="#22C55E" />
              </linearGradient>
              <radialGradient id="boot-star-fill-overlay" cx="72%" cy="68%" r="65%">
                <stop offset="0%" stopColor="#3B82F6" stopOpacity="0.92" />
                <stop offset="55%" stopColor="#38BDF8" stopOpacity="0.35" />
                <stop offset="100%" stopColor="#38BDF8" stopOpacity="0" />
              </radialGradient>

              <linearGradient id="boot-star-ring-grad" x1="0%" y1="0%" x2="100%" y2="100%">
                <stop offset="0%" stopColor="#FACC15" />
                <stop offset="30%" stopColor="#F43F5E" />
                <stop offset="65%" stopColor="#38BDF8" />
                <stop offset="100%" stopColor="#22C55E" />
              </linearGradient>
            </defs>

            <g ref={starArcsRef}>
              <path
                className="boot-star-arc"
                stroke="url(#boot-arc-tr)"
                d="M 0,-96 C 6,-26 26,-6 96,0"
              />
              <path
                className="boot-star-arc"
                stroke="url(#boot-arc-br)"
                d="M 96,0 C 26,6 6,26 0,96"
              />
              <path
                className="boot-star-arc"
                stroke="url(#boot-arc-bl)"
                d="M 0,96 C -6,26 -26,6 -96,0"
              />
              <path
                className="boot-star-arc"
                stroke="url(#boot-arc-tl)"
                d="M -96,0 C -26,-6 -6,-26 0,-96"
              />
            </g>

            <path
              ref={starCoreRef}
              className="boot-star-core"
              fill="url(#boot-star-fill-base)"
              d={STAR_PATH_D}
            />

            <g ref={starSolidRef} className="boot-star-solid">
              <path fill="url(#boot-star-fill-base)" d={STAR_PATH_D} />
              <path fill="url(#boot-star-fill-overlay)" d={STAR_PATH_D} />
            </g>

            <g ref={starRipplesRef}>
              {RIPPLE_INDICES.map((i) => (
                <path key={i} className="boot-star-ripple" d={STAR_PATH_D} />
              ))}
            </g>
          </svg>
        </div>
      </div>
      <button
        type="button"
        onClick={() => skipNowRef.current()}
        onDoubleClick={(e) => e.stopPropagation()}
        className="fixed right-6 bottom-6 z-50 rounded-full border border-white/25 bg-black/45 px-4 py-1.5 text-xs font-medium text-white/90 backdrop-blur-md transition hover:bg-white/20"
      >
        跳过动画 (Esc)
      </button>
    </div>,
    document.body,
  );
}
