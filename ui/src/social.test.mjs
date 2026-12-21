import assert from 'node:assert/strict';
import {
  SOCIAL, findWatchLater, historyHref, historyProgress, isInList, isWatchLater,
  likeToggle, socialListItemUrl, socialListItemsUrl, socialListsUrl,
} from './social.js';

assert.equal(SOCIAL.likes, '/api/likes');
assert.equal(SOCIAL.lists, '/api/lists');
assert.equal(SOCIAL.history, '/api/history');
assert.equal(SOCIAL.renameProfile, '/api/profiles/rename');

assert.equal(socialListsUrl(42), '/api/lists/42');
assert.equal(socialListsUrl('a/b'), '/api/lists/a%2Fb');
assert.equal(socialListItemsUrl(7), '/api/lists/7/items');
assert.equal(socialListItemUrl(7, '12345678'), '/api/lists/7/items/12345678');

assert.equal(isWatchLater('Watch Later'), true);
assert.equal(isWatchLater('  watch later '), true);
assert.equal(isWatchLater('Watch Later 2'), false);
assert.equal(isWatchLater(''), false);
assert.equal(findWatchLater([{ id: 1, name: 'Favs' }, { id: 2, name: 'Watch Later' }]).id, 2);
assert.equal(findWatchLater([{ id: 1, name: 'Favs' }]), null);
assert.equal(findWatchLater(null), null);

assert.deepEqual(likeToggle(true), { liked: false });
assert.deepEqual(likeToggle(false), { liked: true });

assert.equal(isInList(['111', '222'], '222'), true);
assert.equal(isInList(['111'], '222'), false);
assert.equal(isInList(null, '222'), false);

assert.equal(historyHref({ series_id: 's_0123456789', video_id: '12345678' }), '/series/s_0123456789');
assert.equal(historyHref({ video_id: '12345678' }), '/resolve?url=12345678');
assert.equal(historyHref({ series_id: 'nope' }), '/');
assert.equal(historyHref(null), '/');

assert.equal(historyProgress({ duration_ms: 1000, position_ms: 500 }), 0.5);
assert.equal(historyProgress({ duration_ms: 1000, position_ms: 2000 }), 1);
assert.equal(historyProgress({ duration_ms: 0, position_ms: 5 }), null);
assert.equal(historyProgress({ duration_ms: 1000, position_ms: 0 }), null);

console.log('social tests: ok');
