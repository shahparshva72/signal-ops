UPDATE incident_memory_preferences SET mode='local',credential=NULL WHERE mode='sprites';
ALTER TABLE incident_memory_preferences
 DROP CONSTRAINT incident_memory_preferences_mode_check,
 DROP CONSTRAINT incident_memory_preferences_check,
 ADD CONSTRAINT incident_memory_preferences_mode_check CHECK (mode IN ('local','pinecone')),
 ADD CONSTRAINT incident_memory_preferences_check CHECK ((mode='pinecone')=(credential IS NOT NULL));
