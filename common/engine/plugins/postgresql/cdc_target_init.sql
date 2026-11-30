CREATE SCHEMA IF NOT EXISTS addp_transfer;
CREATE TABLE IF NOT EXISTS addp_transfer.apply_positions (
	apply_identity uuid NOT NULL,
	source_identity text NOT NULL,
	target_identity text NOT NULL,
	partition text NOT NULL,
	position_type varchar(50) NOT NULL,
	position_version varchar(20) NOT NULL,
	next_offset bigint NOT NULL CHECK (next_offset >= 0),
	created_at timestamptz NOT NULL DEFAULT now(),
	updated_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (apply_identity, partition)
);
