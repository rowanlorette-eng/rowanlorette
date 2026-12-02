marked.setOptions({
  gfm: true,
  breaks: true,
  pedantic: false,
  smartLists: true,
  smartypants: false,
  xhtml: false,
});

let descriptionExpanded = false;
const videoDescription = document.getElementById("videoDescription");
const descContent = document.getElementById("descContent");
const descToggle = document.getElementById("descToggle");

function toggleDescription() {
  descriptionExpanded = !descriptionExpanded;

  if (descriptionExpanded) {
    // Раскрываем описание
    videoDescription.classList.add("expanded");
    descToggle.textContent = "свернуть";
    videoDescription.style.zIndex = "10";
  } else {
    // Свертываем описание
    videoDescription.classList.remove("expanded");
    descToggle.textContent = "…ещё";
    videoDescription.style.zIndex = "1";
  }
}

// Клик по кнопке "свернуть" закрывает описание
descToggle.addEventListener("click", (e) => {
  e.stopPropagation(); // чтобы не срабатывал клик по блоку
  toggleDescription();
});

// Общий обработчик кликов внутри описания.
// Обрабатывает и таймкоды, и раскрытие описания.
videoDescription.addEventListener("click", (e) => {
  // ============================================================
  // SPOILER
  // ============================================================

  const spoiler = e.target.closest(".spoiler");

  if (spoiler) {
    e.stopPropagation();

    spoiler.classList.toggle("spoiler-revealed");

    return;
  }

  // ============================================================
  // ТАЙМКОД
  // ============================================================

  const timestampButton = e.target.closest(
      ".description-timestamp"
  );

  // Если кликнули по таймкоду
  if (timestampButton) {
    e.stopPropagation();

    const player = document.getElementById("player");

    if (!player) {
      console.error("Video element #player not found");
      return;
    }

    const timestamp = timestampButton.dataset.timestamp;

    if (!timestamp) {
      return;
    }

    const parts = timestamp.split(":").map(Number);

    let seconds;

    if (parts.length === 2) {
      // MM:SS
      const [minutes, secs] = parts;

      if (
          !Number.isInteger(minutes) ||
          !Number.isInteger(secs) ||
          minutes < 0 ||
          secs < 0 ||
          secs > 59
      ) {
        return;
      }

      seconds = minutes * 60 + secs;
    } else if (parts.length === 3) {
      // HH:MM:SS
      const [hours, minutes, secs] = parts;

      if (
          !Number.isInteger(hours) ||
          !Number.isInteger(minutes) ||
          !Number.isInteger(secs) ||
          hours < 0 ||
          minutes < 0 ||
          secs < 0 ||
          minutes > 59 ||
          secs > 59
      ) {
        return;
      }

      seconds =
          hours * 3600 +
          minutes * 60 +
          secs;
    } else {
      return;
    }

    if (!Number.isFinite(seconds) || seconds < 0) {
      return;
    }

    const seekToTimestamp = () => {
      if (!Number.isFinite(player.duration)) {
        return false;
      }

      // Таймкод за пределами видео → конец видео.
      player.currentTime = Math.min(
          seconds,
          player.duration
      );

      // Поведение YouTube:
      // после клика видео начинает воспроизводиться.
      player.play().catch(() => {});

      return true;
    };

    // Если duration уже известна — перематываем сразу.
    if (!seekToTimestamp()) {
      // Если metadata ещё не загружена — ждём её.
      player.addEventListener(
          "loadedmetadata",
          seekToTimestamp,
          { once: true }
      );
    }

    return;
  }

  // Если кликнули НЕ по таймкоду,
  // обычное поведение описания сохраняется.
  if (!descriptionExpanded) {
    toggleDescription();
  }
});

export function updateDescription(text) {
  // Сбрасываем описание
  descriptionExpanded = false;
  videoDescription.classList.remove("expanded");
  descToggle.textContent = "…ещё";

  if (!text) {
    descContent.innerHTML = "";
    videoDescription.style.display = "none";
    return;
  }

  renderDescription(text.trim(), descContent);

  videoDescription.style.display = "block";
}

function processDiscordMarkdown(text) {
  let processed = text;

  // Discord-style spoiler:
  // ||текст|| → <span class="spoiler">текст</span>
  //
  // Здесь НЕ создаём onclick и вообще не вставляем JavaScript.
  processed = processed.replace(
      /\|\|(.+?)\|\|/gs,
      '<span class="spoiler">$1</span>'
  );

  processed = processed.replace(
      /(^|\s)@(\w+)/g,
      (match, space, username) => {
        return `${space}<span class="mention">@${username}</span>`;
      }
  );

  return processed;
}

function renderDescription(markdown, containerElement) {
  try {
    const processedMarkdown = processDiscordMarkdown(markdown);
    const rawHtml = marked.parse(processedMarkdown);
    const safeHtml = DOMPurify.sanitize(rawHtml, {
      ALLOWED_TAGS: [
        "p",
        "br",
        "hr",
        "strong",
        "b",
        "em",
        "i",
        "u",
        "strike",
        "s",
        "del",
        "ins",
        "code",
        "pre",
        "h1",
        "h2",
        "h3",
        "h4",
        "h5",
        "h6",
        "ul",
        "ol",
        "li",
        "a",
        "blockquote",
        "span",
        "div",
        "table",
        "thead",
        "tbody",
        "tr",
        "th",
        "td",
        "img",
      ],
      ALLOWED_ATTR: [
        "href",
        "target",
        "rel",
        "src",
        "alt",
        "title",
        "class",
        "id",
        "style",
      ],
      ALLOWED_URI_REGEXP:
        /^(?:(?:(?:f|ht)tps?|mailto|tel|callto|sms|cid|xmpp):|[^a-z]|[a-z+.\-]+(?:[^a-z+.\-:]|$))/i,
    });

    // Вставляем HTML в контейнер
    containerElement.innerHTML = safeHtml;

    makeTimestampsClickable(containerElement);

    // Обработка ссылок
    containerElement.querySelectorAll("a").forEach((a) => {
      const href = a.getAttribute("href");
      if (href && !href.toLowerCase().startsWith("javascript:")) {
        a.target = "_blank";
        a.rel = "noopener noreferrer";
      }
    });

    // Подсветка кода
    if (typeof Prism !== "undefined") {
      containerElement.querySelectorAll("pre code").forEach((block) => {
        Prism.highlightElement(block);
      });
    }
  } catch (e) {
    console.error("Error rendering markdown:", e);
    containerElement.textContent = markdown;
  }
}

function makeTimestampsClickable(containerElement) {
  const timestampRegex =
      /(?<![\d:])(?:\d{1,2}:)?\d{1,2}:\d{2}(?![\d:])/g;

  const walker = document.createTreeWalker(
      containerElement,
      NodeFilter.SHOW_TEXT,
      {
        acceptNode(node) {
          const parent = node.parentElement;

          if (!parent) {
            return NodeFilter.FILTER_REJECT;
          }

          // Не трогаем таймкоды внутри:
          // ссылок, code, pre и уже обработанных элементов.
          if (
              parent.closest(
                  "a, code, pre, .description-timestamp"
              )
          ) {
            return NodeFilter.FILTER_REJECT;
          }

          timestampRegex.lastIndex = 0;

          return timestampRegex.test(node.nodeValue)
              ? NodeFilter.FILTER_ACCEPT
              : NodeFilter.FILTER_REJECT;
        },
      }
  );

  const textNodes = [];

  while (walker.nextNode()) {
    textNodes.push(walker.currentNode);
  }

  for (const textNode of textNodes) {
    const text = textNode.nodeValue;

    timestampRegex.lastIndex = 0;

    const fragment = document.createDocumentFragment();

    let lastIndex = 0;
    let match;

    while ((match = timestampRegex.exec(text)) !== null) {
      const timestamp = match[0];
      const start = match.index;

      // Текст до таймкода
      if (start > lastIndex) {
        fragment.appendChild(
            document.createTextNode(
                text.slice(lastIndex, start)
            )
        );
      }

      // Создаём кнопку через DOM API.
      // Пользовательский текст не интерпретируется как HTML.
      const button = document.createElement("button");

      button.type = "button";
      button.className = "description-timestamp";
      button.textContent = timestamp;
      button.dataset.timestamp = timestamp;

      fragment.appendChild(button);

      lastIndex = start + timestamp.length;
    }

    // Текст после последнего таймкода
    if (lastIndex < text.length) {
      fragment.appendChild(
          document.createTextNode(
              text.slice(lastIndex)
          )
      );
    }

    textNode.replaceWith(fragment);
  }
}