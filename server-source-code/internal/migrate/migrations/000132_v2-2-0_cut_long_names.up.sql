UPDATE hosts SET friendly_name = left(friendly_name, 255) WHERE char_length(friendly_name) > 255;

UPDATE users SET first_name = left(first_name, 255), last_name = left(last_name, 255) WHERE char_length(first_name) > 255 OR char_length(last_name) > 255;

UPDATE notification_destinations SET display_name = left(display_name, 255) WHERE char_length(display_name) > 255;

UPDATE scheduled_reports SET name = left(name, 255) WHERE char_length(name) > 255;
