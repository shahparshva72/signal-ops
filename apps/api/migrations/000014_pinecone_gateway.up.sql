ALTER TABLE incident_memory_preferences
 DROP CONSTRAINT incident_memory_preferences_mode_check,
 DROP CONSTRAINT incident_memory_preferences_check,
 ADD CONSTRAINT incident_memory_preferences_mode_check CHECK (mode IN ('local','pinecone','sprites')),
 ADD CONSTRAINT incident_memory_preferences_check CHECK ((mode IN ('pinecone','sprites'))=(credential IS NOT NULL));
