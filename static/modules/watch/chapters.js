// modules/watch/chapters.js

let chaptersContainer = null;
let chaptersData = [];
let totalDuration = 0;
let currentChapterIndex = -1;

/**
 * Парсит таймкоды из описания видео.
 * Поддерживает форматы: 0:00, 1:23, 1:23:45
 * Разделители: -, –, —, :
 */
export function parseChapters(description) {
  if (!description || typeof description !== "string") return [];

  const chapters = [];
  const seenTimes = new Set();

  // Универсальный regex:
  // 1. Опциональные скобки: [ ( { или ничего
  // 2. Таймкод: 0:00, 00:00, 1:23:45, 01:23:45
  // 3. Опциональные закрывающие скобки: ] ) }
  // 4. Разделитель: любые не-буквенные символы (пробел, -, ✦, •, и т.д.)
  // 5. Название: всё до конца строки
  const lineRegex =
    /^\s*[\[\(\{]?\s*(\d{1,2}:\d{2}(?::\d{2})?)\s*[\]\)\}]?\s*[-–—:•·✦★☆✧✪✫✬✭✮✯❂✵✶✷✸✹✺✻✼❃❉❊❋※⁂⁎⁑✢✣✤✥|\s]*\s*(.+?)\s*$/;

  const lines = description.split(/\r?\n/);

  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line) continue;

    const match = line.match(lineRegex);
    if (!match) continue;

    const timeStr = match[1];
    let title = (match[2] || "").trim();

    // Чистим название от мусора
    title = title
      .replace(/^[✦★☆✧✪✫✬✭✮✯❂✵✶✷✸✹✺✻✼❃❉❊❋※⁂⁎⁑✢✣✤✥\-–—•·|:\s]+/, "")
      .replace(/[✦★☆✧✪✫✬✭✮✯❂✵✶✷✸✹✺✻✼❃❉❊❋※⁂⁎⁑✢✣✤✥]+$/, "")
      .trim();

    if (!title || title.length < 2) continue;

    // Отсеиваем строки-заголовки типа "TRACKLIST", "TRACK IDs:"
    if (/^(tracklist|track\s*ids?|треклист|треки)[\s:]*$/i.test(title)) {
      continue;
    }

    const seconds = timeToSeconds(timeStr);
    if (seconds === null) continue;

    // Защита от дубликатов
    if (seenTimes.has(seconds)) continue;
    seenTimes.add(seconds);

    chapters.push({
      time: seconds,
      title: title,
      timeStr: timeStr,
    });
  }

  chapters.sort((a, b) => a.time - b.time);
  return chapters;
}

/**
 * Преобразует "1:23:45" или "1:23" в секунды.
 */
function timeToSeconds(timeStr) {
  const parts = timeStr.split(":").map(Number);

  if (parts.some(isNaN)) return null;

  if (parts.length === 3) {
    return parts[0] * 3600 + parts[1] * 60 + parts[2];
  }
  if (parts.length === 2) {
    return parts[0] * 60 + parts[1];
  }
  return null;
}

/**
 * Инициализирует контейнер глав.
 * Вызывается один раз после загрузки DOM.
 */
export function initChapters(seekElement) {
  if (!seekElement) return;

  const wrapper = seekElement.parentElement;
  if (!wrapper) return;

  // Удаляем старый контейнер, если был
  const existing = wrapper.querySelector(".chapters-container");
  if (existing) existing.remove();

  chaptersContainer = document.createElement("div");
  chaptersContainer.className = "chapters-container";

  // Полностью повторяем позиционирование seek
  chaptersContainer.style.position = "absolute";
  chaptersContainer.style.left = "16px";
  chaptersContainer.style.right = "16px";
  chaptersContainer.style.bottom = "50px";
  chaptersContainer.style.height = "6px";
  chaptersContainer.style.display = "flex";
  chaptersContainer.style.width = "auto";
  chaptersContainer.style.borderRadius = "999px";
  chaptersContainer.style.pointerEvents = "auto";
  chaptersContainer.style.zIndex = "4";
  chaptersContainer.style.opacity = "0";
  chaptersContainer.style.transform = "translateY(20px)";
  chaptersContainer.style.transition =
    "opacity 0.25s ease, transform 0.25s ease";

  const bufferEl = wrapper.querySelector(".buffer");
  if (bufferEl) {
    bufferEl.insertAdjacentElement("afterend", chaptersContainer);
  } else {
    wrapper.insertBefore(chaptersContainer, seekElement);
  }

  // ============================================================
  // Создаём ОТДЕЛЬНЫЙ thumb — вне chaptersContainer,
  // чтобы overflow: hidden на контейнере его не обрезал
  // ============================================================
  const existingThumb = wrapper.querySelector(".chapter-thumb");
  if (existingThumb) existingThumb.remove();

  const thumb = document.createElement("div");
  thumb.className = "chapter-thumb";
  thumb.style.position = "absolute";
  thumb.style.left = "16px";
  thumb.style.right = "16px";
  thumb.style.bottom = "50px";
  thumb.style.height = "6px";
  thumb.style.pointerEvents = "none";
  thumb.style.zIndex = "6"; // ВЫШЕ chaptersContainer (4) и seek (5)
  thumb.style.opacity = "0";
  thumb.style.transform = "translateY(20px)";
  thumb.style.transition = "opacity 0.25s ease, transform 0.25s ease";

  // Внутренний круг, который будет двигаться по горизонтали
  const thumbDot = document.createElement("div");
  thumbDot.className = "chapter-thumb-dot";
  thumbDot.style.position = "absolute";
  thumbDot.style.top = "50%";
  thumbDot.style.left = "0%";
  thumbDot.style.width = "12px";
  thumbDot.style.height = "12px";
  thumbDot.style.borderRadius = "50%";
  thumbDot.style.background = "#fff";
  thumbDot.style.transform = "translate(-50%, -50%)";
  thumbDot.style.boxShadow = "0 0 0 3px rgba(255, 255, 255, 0.25)";
  thumbDot.style.transition = "none";

  thumb.appendChild(thumbDot);
  wrapper.appendChild(thumb);
}

/**
 * Управляет видимостью контейнера глав.
 * Вызывается из showControls/hideControls.
 */
export function setChaptersVisibility(visible) {
  if (!chaptersContainer) return;

  const wrapper = chaptersContainer.parentElement;
  const thumb = wrapper ? wrapper.querySelector(".chapter-thumb") : null;

  if (visible) {
    chaptersContainer.style.opacity = "1";
    chaptersContainer.style.transform = "translateY(0)";
    if (thumb) {
      thumb.style.opacity = "1";
      thumb.style.transform = "translateY(0)";
    }
  } else {
    chaptersContainer.style.opacity = "0";
    chaptersContainer.style.transform = "translateY(20px)";
    if (thumb) {
      thumb.style.opacity = "0";
      thumb.style.transform = "translateY(20px)";
    }
  }
}

/**
 * Строит сегменты на таймлайне.
 */
export function buildChapters(chapters, duration) {
  if (!chaptersContainer) return;

  // Полный сброс перед построением
  chaptersData = [];
  totalDuration = 0;
  currentChapterIndex = -1;
  chaptersContainer.innerHTML = "";

  // Только теперь заполняем
  chaptersData = chapters;
  totalDuration = duration || 0;

  if (!chapters.length || !totalDuration) {
    return;
  }

  // Добавляем "нулевую" главу, если первая начинается не с 0
  const allChapters = [...chapters];
  if (allChapters[0].time > 0) {
    allChapters.unshift({
      time: 0,
      title: "Начало",
      timeStr: "0:00",
    });
  }

  for (let i = 0; i < allChapters.length; i++) {
    const start = allChapters[i].time;
    const end =
      i + 1 < allChapters.length ? allChapters[i + 1].time : totalDuration;

    const startPercent = (start / totalDuration) * 100;
    const endPercent = (end / totalDuration) * 100;
    const widthPercent = endPercent - startPercent;

    const segment = document.createElement("div");
    segment.className = "chapter-segment";
    segment.dataset.index = i;
    segment.dataset.start = startPercent;
    segment.dataset.end = endPercent;
    segment.dataset.title = allChapters[i].title;
    segment.dataset.time = allChapters[i].timeStr;
    segment.style.width = widthPercent + "%";
    segment.style.position = "relative";
    segment.style.height = "100%";
    segment.style.flexShrink = "0";
    segment.style.borderRight =
      i < allChapters.length - 1 ? "2px solid rgba(18, 18, 18, 0.9)" : "none";
    segment.style.boxSizing = "border-box";

    // Внутренний прогресс
    const progress = document.createElement("div");
    progress.className = "chapter-progress";
    progress.style.position = "absolute";
    progress.style.left = "0";
    progress.style.top = "0";
    progress.style.height = "100%";
    progress.style.width = "0%";
    progress.style.background = "rgba(255, 255, 255, 0.9)";
    progress.style.transition = "none";
    progress.style.willChange = "width";
    progress.style.borderRadius = "999px";
    segment.appendChild(progress);

    // Tooltip с названием
    const tooltip = document.createElement("div");
    tooltip.className = "chapter-tooltip";
    tooltip.textContent = `${allChapters[i].timeStr} — ${allChapters[i].title}`;
    segment.appendChild(tooltip);

    chaptersContainer.appendChild(segment);
  }
  void chaptersContainer.offsetHeight;
}

/**
 * Обновляет прогресс внутри глав при seek.
 */
export function updateChaptersProgress(currentTime) {
  if (!chaptersContainer || !chaptersData.length || !totalDuration) return;

  const currentPercent = (currentTime / totalDuration) * 100;

  const segments = chaptersContainer.querySelectorAll(".chapter-segment");

  segments.forEach((segment) => {
    const start = parseFloat(segment.dataset.start);
    const end = parseFloat(segment.dataset.end);
    const progress = segment.querySelector(".chapter-progress");

    if (!progress) return;

    let percent = 0;

    if (currentPercent >= end) {
      percent = 100;
    } else if (currentPercent > start) {
      percent = ((currentPercent - start) / (end - start)) * 100;
    }

    progress.style.width = percent + "%";
  });

  // Определяем текущую главу
  let newIndex = -1;
  for (let i = 0; i < chaptersData.length; i++) {
    const nextTime =
      i + 1 < chaptersData.length ? chaptersData[i + 1].time : totalDuration;

    if (currentTime >= chaptersData[i].time && currentTime < nextTime) {
      newIndex = i;
      break;
    }
  }

  if (newIndex !== currentChapterIndex) {
    currentChapterIndex = newIndex;
    dispatchChapterChange(newIndex);
  }
}

/**
 * Возвращает текущую главу.
 */
export function getCurrentChapter() {
  if (currentChapterIndex < 0 || currentChapterIndex >= chaptersData.length) {
    return null;
  }
  return chaptersData[currentChapterIndex];
}

/**
 * Возвращает все главы.
 */
export function getChapters() {
  return chaptersData;
}

/**
 * Сбрасывает состояние глав.
 */
export function resetChapters() {
  chaptersData = [];
  totalDuration = 0;
  currentChapterIndex = -1;
  if (chaptersContainer) {
    chaptersContainer.innerHTML = "";
    chaptersContainer.style.opacity = "0";
    chaptersContainer.style.transform = "translateY(20px)";
  }
}

/**
 * Инициализирует tooltip для таймлайна.
 * Следит за движением мыши и показывает время + название главы.
 */
export function initTimelineTooltip(seekElement, playerElement) {
  if (!seekElement || !playerElement) return;

  const wrapper = seekElement.parentElement;
  if (!wrapper) return;

  // Удаляем старый tooltip, если был
  const existing = wrapper.querySelector(".timeline-hover-tooltip");
  if (existing) existing.remove();

  const tooltip = document.createElement("div");
  tooltip.className = "timeline-hover-tooltip";
  tooltip.style.position = "absolute";
  tooltip.style.bottom = "62px";
  tooltip.style.padding = "4px 10px";
  tooltip.style.background = "rgba(0, 0, 0, 0.9)";
  tooltip.style.color = "#fff";
  tooltip.style.fontSize = "12px";
  tooltip.style.borderRadius = "6px";
  tooltip.style.whiteSpace = "nowrap";
  tooltip.style.pointerEvents = "none";
  tooltip.style.opacity = "0";
  tooltip.style.transform = "translateX(-50%) translateY(4px)";
  tooltip.style.transition = "opacity 0.15s ease, transform 0.15s ease";
  tooltip.style.zIndex = "30";
  tooltip.style.boxShadow = "0 2px 10px rgba(0, 0, 0, 0.5)";

  wrapper.appendChild(tooltip);

  const formatTime = (sec) => {
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = Math.floor(sec % 60);
    if (h > 0) {
      return `${h}:${m.toString().padStart(2, "0")}:${s
        .toString()
        .padStart(2, "0")}`;
    }
    return `${m}:${s.toString().padStart(2, "0")}`;
  };

  const getChapterForTime = (time) => {
    if (!chaptersData.length) return null;

    let result = null;
    for (let i = 0; i < chaptersData.length; i++) {
      if (chaptersData[i].time <= time) {
        result = chaptersData[i];
      } else {
        break;
      }
    }
    return result;
  };

  const onMouseMove = (e) => {
    const duration = playerElement.duration;
    if (!duration || !isFinite(duration)) {
      tooltip.style.opacity = "0";
      return;
    }

    const rect = seekElement.getBoundingClientRect();
    const x = e.clientX - rect.left;
    const percent = Math.max(0, Math.min(1, x / rect.width));
    const time = percent * duration;

    // Позиция tooltip относительно wrapper
    const wrapperRect = wrapper.getBoundingClientRect();
    const tooltipX = e.clientX - wrapperRect.left;
    tooltip.style.left = tooltipX + "px";

    // Собираем текст
    const timeStr = formatTime(time);
    const chapter = getChapterForTime(time);

    if (chapter) {
      tooltip.textContent = `${timeStr} — ${chapter.title}`;
    } else {
      tooltip.textContent = timeStr;
    }

    tooltip.style.opacity = "1";
    tooltip.style.transform = "translateX(-50%) translateY(0)";
  };

  const onMouseLeave = () => {
    tooltip.style.opacity = "0";
    tooltip.style.transform = "translateX(-50%) translateY(4px)";
  };

  seekElement.addEventListener("mousemove", onMouseMove);
  seekElement.addEventListener("mouseleave", onMouseLeave);

  // Также на chapters-container (он перекрывает seek)
  if (chaptersContainer) {
    chaptersContainer.style.pointerEvents = "auto";
    chaptersContainer.addEventListener("mousemove", onMouseMove);
    chaptersContainer.addEventListener("mouseleave", onMouseLeave);
  }
}

/**
 * Обновляет положение thumb на таймлайне.
 * НЕ зависит от chaptersData — работает всегда.
 */
export function updateThumbPosition(currentTime, duration) {
  if (!duration || !isFinite(duration) || duration <= 0) return;

  const wrapper = document.querySelector(".video-wrapper");
  if (!wrapper) return;

  const thumbDot = wrapper.querySelector(".chapter-thumb-dot");
  if (!thumbDot) return;

  const percent = (currentTime / duration) * 100;
  thumbDot.style.left = percent + "%";
}

/**
 * Отправляет событие смены главы.
 */
function dispatchChapterChange(index) {
  const chapter = chaptersData[index] || null;
  document.dispatchEvent(
    new CustomEvent("chapterchange", {
      detail: {
        index: index,
        chapter: chapter,
      },
    }),
  );
}
