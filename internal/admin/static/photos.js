// Cherry staff UI: the live Photos pages (Moderation -> Photos and the Recycle Bin's photos). Every few seconds the first page is
// read again (data-live-url, the same template) and its cards are moved into this one: new pictures appear, a card whose state
// changed (the image filter's result) is replaced, and a picture that left the list goes. No markup is built here.
(function () {
  'use strict';

  var feed = document.querySelector('[data-photo-feed]');
  if (!feed || !window.fetch || !window.DOMParser) {
    return;
  }
  var liveURL = feed.getAttribute('data-live-url') || '';
  var pageSize = parseInt(feed.getAttribute('data-page-size') || '0', 10) || 0;
  var grid = feed.querySelector('[data-photo-grid]');
  var emptyEl = feed.querySelector('[data-photo-empty]');
  var statusEl = feed.querySelector('[data-photo-status]');
  var toggleBtn = feed.querySelector('[data-photo-toggle]');
  var pendingBtn = feed.querySelector('[data-photo-pending]');
  if (!liveURL || !grid || !statusEl || !toggleBtn || !pendingBtn) {
    return; // an older page: not live
  }

  var pollMs = 5000;
  var maxCards = 240;
  var paused = false;
  var expired = false;
  var polling = false;
  var timer = null;
  var latest = null; // the cards of the last answer, while new ones wait because the reader scrolled down

  function cardsOf(root) {
    return Array.prototype.slice.call(root.querySelectorAll('.photo-card[data-id]'));
  }

  function byID(cards) {
    var map = new Map();
    cards.forEach(function (c) {
      map.set(c.getAttribute('data-id'), c);
    });
    return map;
  }

  // A card with a reason typed in, or with the focus, is left alone.
  function inUse(card) {
    var input = card.querySelector('input[name="reason"]');
    return card.contains(document.activeElement) || !!(input && input.value);
  }

  // refresh replaces the cards that changed and returns how many of fresh are new.
  function refresh(fresh) {
    var shown = byID(cardsOf(grid));
    var added = 0;
    fresh.forEach(function (card) {
      var old = shown.get(card.getAttribute('data-id'));
      if (!old) {
        added++;
        return;
      }
      old.classList.remove('photo-new');
      if (!old.isEqualNode(card) && !inUse(old)) {
        old.replaceWith(document.importNode(card, true));
      }
    });
    return added;
  }

  // apply makes the top of the grid the cards of fresh, in their order, and keeps the older ones below.
  function apply(fresh) {
    var want = byID(fresh);
    var shown = cardsOf(grid);
    var last = fresh.length ? fresh[fresh.length - 1].getAttribute('data-id') : '';
    var whole = fresh.length < pageSize; // the answer is the whole list
    var reach = shown.findIndex(function (c) {
      return c.getAttribute('data-id') === last;
    });
    shown.forEach(function (c, i) {
      if (!want.has(c.getAttribute('data-id')) && (whole || i < reach) && !inUse(c)) {
        c.remove();
      }
    });
    var have = byID(cardsOf(grid));
    var next = null;
    for (var i = fresh.length - 1; i >= 0; i--) {
      var card = have.get(fresh[i].getAttribute('data-id'));
      if (!card) {
        card = document.importNode(fresh[i], true);
        card.classList.add('photo-new');
        grid.insertBefore(card, next || grid.firstChild);
      }
      next = card;
    }
    cardsOf(grid).slice(maxCards).forEach(function (c) {
      c.remove();
    });
    if (emptyEl) {
      emptyEl.hidden = cardsOf(grid).length > 0;
    }
  }

  function showPending(n) {
    pendingBtn.hidden = n === 0;
    pendingBtn.textContent = n + (n === 1 ? ' new picture ↑' : ' new pictures ↑');
  }

  function flush() {
    if (latest) {
      apply(latest);
      latest = null;
    }
    showPending(0);
  }

  function updateStatus() {
    toggleBtn.hidden = expired;
    toggleBtn.textContent = paused ? 'Resume' : 'Pause';
    statusEl.textContent = '';
    if (expired) {
      statusEl.className = 'chat-status is-expired';
      statusEl.appendChild(document.createTextNode('Session expired — '));
      var a = document.createElement('a');
      a.setAttribute('href', '/auth/login?next=' + encodeURIComponent(window.location.pathname + window.location.search));
      a.textContent = 'sign in again';
      statusEl.appendChild(a);
      return;
    }
    statusEl.className = 'chat-status ' + (paused ? 'is-paused' : 'is-live');
    statusEl.textContent = paused ? 'Paused' : 'Live';
  }

  function schedule() {
    window.clearTimeout(timer);
    if (!paused && !expired && !document.hidden) {
      timer = window.setTimeout(poll, pollMs);
    }
  }

  function poll() {
    if (polling || paused || expired || document.hidden) {
      return;
    }
    polling = true;
    fetch(liveURL, { credentials: 'same-origin', cache: 'no-store' })
      .then(function (r) {
        if (r.status === 401) {
          expired = true;
          updateStatus();
          return null;
        }
        if (!r.ok) {
          throw new Error('HTTP ' + r.status);
        }
        return r.text();
      })
      .then(function (text) {
        if (text === null || paused) {
          return;
        }
        var page = new DOMParser().parseFromString(text, 'text/html');
        if (!page.querySelector('[data-photo-grid]')) {
          return;
        }
        var fresh = cardsOf(page);
        var added = refresh(fresh);
        latest = fresh;
        if (window.scrollY < 160) {
          flush();
        } else {
          showPending(added);
        }
      })
      .catch(function () { /* the next round tries again */ })
      .then(function () {
        polling = false;
        schedule();
      });
  }

  toggleBtn.addEventListener('click', function () {
    paused = !paused;
    updateStatus();
    if (paused) {
      window.clearTimeout(timer);
    } else {
      poll();
    }
  });
  pendingBtn.addEventListener('click', function () {
    flush();
    window.scrollTo({ top: 0, behavior: 'smooth' });
  });
  window.addEventListener('scroll', function () {
    if (!pendingBtn.hidden && window.scrollY < 40) {
      flush();
    }
  }, { passive: true });
  document.addEventListener('visibilitychange', function () {
    if (document.hidden) {
      window.clearTimeout(timer);
    } else {
      poll();
    }
  });

  updateStatus();
  schedule();
})();
