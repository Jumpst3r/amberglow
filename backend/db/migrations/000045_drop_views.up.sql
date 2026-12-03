-- Drop the Views feature.
--
-- Views were AI-generated thematic groupings of a collection on a kanban
-- board. The feature has been removed from the product, so its tables go with
-- it rather than lingering as dead schema. view_document_tags and view_tags
-- cascade from views, but they are dropped explicitly so the order is obvious.
DROP TABLE IF EXISTS view_document_tags;
DROP TABLE IF EXISTS view_tags;
DROP TABLE IF EXISTS views;
