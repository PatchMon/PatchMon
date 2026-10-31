-- name: GlobalSearch :many
WITH host_results AS (
    SELECT
        id,
        COALESCE(friendly_name, hostname, '')::text AS name,
        'host'::text AS type,
        COALESCE(os_type || ' ' || os_version, '')::text AS description,
        1 AS cat,
        ROW_NUMBER() OVER (ORDER BY last_update DESC NULLS LAST, id) AS rn
    FROM (
        SELECT * FROM hosts
        WHERE @include_hosts::bool
          AND (friendly_name ILIKE @pattern::text ESCAPE '\'
            OR hostname ILIKE @pattern::text ESCAPE '\'
            OR ip ILIKE @pattern::text ESCAPE '\'
            OR notes ILIKE @pattern::text ESCAPE '\')
        ORDER BY last_update DESC NULLS LAST, id
        LIMIT @per_category::int
    ) t
),
package_results AS (
    SELECT
        id,
        name::text AS name,
        'package'::text AS type,
        COALESCE(description, category, '')::text AS description,
        2 AS cat,
        ROW_NUMBER() OVER (ORDER BY name ASC, id) AS rn
    FROM (
        SELECT * FROM packages
        WHERE @include_packages::bool
          AND name ILIKE @pattern::text ESCAPE '\'
        ORDER BY name ASC, id
        LIMIT @per_category::int
    ) t
),
repository_results AS (
    SELECT
        id,
        name::text AS name,
        'repository'::text AS type,
        COALESCE(url, '')::text AS description,
        3 AS cat,
        ROW_NUMBER() OVER (ORDER BY name ASC, id) AS rn
    FROM (
        SELECT * FROM repositories
        WHERE @include_hosts::bool
          AND (name ILIKE @pattern::text ESCAPE '\'
            OR url ILIKE @pattern::text ESCAPE '\'
            OR description ILIKE @pattern::text ESCAPE '\')
        ORDER BY name ASC, id
        LIMIT @per_category::int
    ) t
),
host_group_results AS (
    SELECT
        id,
        name::text AS name,
        'host_group'::text AS type,
        COALESCE(description, '')::text AS description,
        4 AS cat,
        ROW_NUMBER() OVER (ORDER BY name ASC, id) AS rn
    FROM (
        SELECT * FROM host_groups
        WHERE @include_hosts::bool
          AND (name ILIKE @pattern::text ESCAPE '\'
            OR description ILIKE @pattern::text ESCAPE '\')
        ORDER BY name ASC, id
        LIMIT @per_category::int
    ) t
),
user_results AS (
    SELECT
        id,
        username::text AS name,
        'user'::text AS type,
        (COALESCE(email, '') || CASE WHEN first_name IS NOT NULL OR last_name IS NOT NULL
            THEN ' - ' || COALESCE(first_name, '') || ' ' || COALESCE(last_name, '')
            ELSE '' END)::text AS description,
        5 AS cat,
        ROW_NUMBER() OVER (ORDER BY username ASC, id) AS rn
    FROM (
        SELECT * FROM users
        WHERE @include_users::bool
          AND (username ILIKE @pattern::text ESCAPE '\'
            OR email ILIKE @pattern::text ESCAPE '\'
            OR first_name ILIKE @pattern::text ESCAPE '\'
            OR last_name ILIKE @pattern::text ESCAPE '\')
        ORDER BY username ASC, id
        LIMIT @per_category::int
    ) t
),
docker_container_results AS (
    SELECT
        id,
        name::text AS name,
        'docker_container'::text AS type,
        COALESCE(image_name || ':' || image_tag || ' (' || status || ')', '')::text AS description,
        6 AS cat,
        ROW_NUMBER() OVER (ORDER BY name ASC, id) AS rn
    FROM (
        SELECT * FROM docker_containers
        WHERE @include_docker::bool
          AND (name ILIKE @pattern::text ESCAPE '\'
            OR image_name ILIKE @pattern::text ESCAPE '\'
            OR container_id ILIKE @pattern::text ESCAPE '\')
        ORDER BY name ASC, id
        LIMIT @per_category::int
    ) t
),
docker_image_results AS (
    SELECT
        id,
        COALESCE(repository || ':' || tag, '')::text AS name,
        'docker_image'::text AS type,
        COALESCE(source, '')::text AS description,
        7 AS cat,
        ROW_NUMBER() OVER (ORDER BY repository ASC, id) AS rn
    FROM (
        SELECT * FROM docker_images
        WHERE @include_docker::bool
          AND (repository ILIKE @pattern::text ESCAPE '\'
            OR tag ILIKE @pattern::text ESCAPE '\'
            OR image_id ILIKE @pattern::text ESCAPE '\')
          AND (EXISTS (SELECT 1 FROM docker_containers dc0 WHERE dc0.image_id = docker_images.id) OR EXISTS (SELECT 1 FROM docker_host_images dhi0 WHERE dhi0.image_id = docker_images.id))
        ORDER BY repository ASC, id
        LIMIT @per_category::int
    ) t
)
SELECT r.id, r.name, r.type, r.description
FROM (
    SELECT * FROM host_results
    UNION ALL
    SELECT * FROM package_results
    UNION ALL
    SELECT * FROM repository_results
    UNION ALL
    SELECT * FROM host_group_results
    UNION ALL
    SELECT * FROM user_results
    UNION ALL
    SELECT * FROM docker_container_results
    UNION ALL
    SELECT * FROM docker_image_results
) AS r
ORDER BY r.cat, r.rn;

-- name: GlobalSearchCounts :one
SELECT
    (CASE WHEN @include_hosts::bool THEN (SELECT COUNT(*) FROM hosts
        WHERE friendly_name ILIKE @pattern::text ESCAPE '\'
           OR hostname ILIKE @pattern::text ESCAPE '\'
           OR ip ILIKE @pattern::text ESCAPE '\'
           OR notes ILIKE @pattern::text ESCAPE '\') ELSE 0 END)::bigint AS hosts,
    (CASE WHEN @include_packages::bool THEN (SELECT COUNT(*) FROM packages
        WHERE name ILIKE @pattern::text ESCAPE '\') ELSE 0 END)::bigint AS packages,
    (CASE WHEN @include_hosts::bool THEN (SELECT COUNT(*) FROM repositories
        WHERE name ILIKE @pattern::text ESCAPE '\'
           OR url ILIKE @pattern::text ESCAPE '\'
           OR description ILIKE @pattern::text ESCAPE '\') ELSE 0 END)::bigint AS repositories,
    (CASE WHEN @include_hosts::bool THEN (SELECT COUNT(*) FROM host_groups
        WHERE name ILIKE @pattern::text ESCAPE '\'
           OR description ILIKE @pattern::text ESCAPE '\') ELSE 0 END)::bigint AS host_groups,
    (CASE WHEN @include_users::bool THEN (SELECT COUNT(*) FROM users
        WHERE username ILIKE @pattern::text ESCAPE '\'
           OR email ILIKE @pattern::text ESCAPE '\'
           OR first_name ILIKE @pattern::text ESCAPE '\'
           OR last_name ILIKE @pattern::text ESCAPE '\') ELSE 0 END)::bigint AS users,
    (CASE WHEN @include_docker::bool THEN (SELECT COUNT(*) FROM docker_containers
        WHERE name ILIKE @pattern::text ESCAPE '\'
           OR image_name ILIKE @pattern::text ESCAPE '\'
           OR container_id ILIKE @pattern::text ESCAPE '\') ELSE 0 END)::bigint AS docker_containers,
    (CASE WHEN @include_docker::bool THEN (SELECT COUNT(*) FROM docker_images
        WHERE (repository ILIKE @pattern::text ESCAPE '\'
           OR tag ILIKE @pattern::text ESCAPE '\'
           OR image_id ILIKE @pattern::text ESCAPE '\')
          AND (EXISTS (SELECT 1 FROM docker_containers dc0 WHERE dc0.image_id = docker_images.id) OR EXISTS (SELECT 1 FROM docker_host_images dhi0 WHERE dhi0.image_id = docker_images.id))) ELSE 0 END)::bigint AS docker_images;
