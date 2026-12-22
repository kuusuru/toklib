-- episode_range_size joins the admin_settings allow-list (6..48 episodes per
-- range tab). The 0007 triggers are recreated with the extra integer case;
-- existing rows are untouched and both guards stay in force.
DROP TRIGGER IF EXISTS admin_settings_guard_insert;
DROP TRIGGER IF EXISTS admin_settings_guard_update;

CREATE TRIGGER admin_settings_guard_insert
BEFORE INSERT ON admin_settings
WHEN NOT (
  (NEW.key IN ('player_up_next_enabled','player_autoplay_default','translator_paused','featured_shelf_enabled','paywall_enabled') AND NEW.value IN ('0','1'))
  OR (NEW.key = 'player_up_next_seconds' AND NEW.value = CAST(CAST(NEW.value AS INTEGER) AS TEXT) AND CAST(NEW.value AS INTEGER) BETWEEN 3 AND 10)
  OR (NEW.key = 'custom_lists_limit' AND NEW.value = CAST(CAST(NEW.value AS INTEGER) AS TEXT) AND CAST(NEW.value AS INTEGER) BETWEEN 1 AND 100)
  OR (NEW.key = 'free_episode_limit' AND NEW.value = CAST(CAST(NEW.value AS INTEGER) AS TEXT) AND CAST(NEW.value AS INTEGER) BETWEEN 1 AND 50)
  OR (NEW.key = 'episode_range_size' AND NEW.value = CAST(CAST(NEW.value AS INTEGER) AS TEXT) AND CAST(NEW.value AS INTEGER) BETWEEN 6 AND 48)
  OR (NEW.key = 'featured_shelf_genre' AND (NEW.value = '' OR (NEW.value GLOB '[a-z0-9]*' AND NEW.value NOT GLOB '*[^a-z0-9-]*')))
  OR (NEW.key = 'featured_shelf_label' AND length(NEW.value) <= 40)
)
BEGIN SELECT RAISE(ABORT, 'invalid admin setting'); END;

CREATE TRIGGER admin_settings_guard_update
BEFORE UPDATE ON admin_settings
WHEN NOT (
  (NEW.key IN ('player_up_next_enabled','player_autoplay_default','translator_paused','featured_shelf_enabled','paywall_enabled') AND NEW.value IN ('0','1'))
  OR (NEW.key = 'player_up_next_seconds' AND NEW.value = CAST(CAST(NEW.value AS INTEGER) AS TEXT) AND CAST(NEW.value AS INTEGER) BETWEEN 3 AND 10)
  OR (NEW.key = 'custom_lists_limit' AND NEW.value = CAST(CAST(NEW.value AS INTEGER) AS TEXT) AND CAST(NEW.value AS INTEGER) BETWEEN 1 AND 100)
  OR (NEW.key = 'free_episode_limit' AND NEW.value = CAST(CAST(NEW.value AS INTEGER) AS TEXT) AND CAST(NEW.value AS INTEGER) BETWEEN 1 AND 50)
  OR (NEW.key = 'episode_range_size' AND NEW.value = CAST(CAST(NEW.value AS INTEGER) AS TEXT) AND CAST(NEW.value AS INTEGER) BETWEEN 6 AND 48)
  OR (NEW.key = 'featured_shelf_genre' AND (NEW.value = '' OR (NEW.value GLOB '[a-z0-9]*' AND NEW.value NOT GLOB '*[^a-z0-9-]*')))
  OR (NEW.key = 'featured_shelf_label' AND length(NEW.value) <= 40)
)
BEGIN SELECT RAISE(ABORT, 'invalid admin setting'); END;
