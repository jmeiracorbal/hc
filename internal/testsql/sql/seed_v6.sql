INSERT INTO projects(id,root,enrolled_at) VALUES ('p1','/p1',1),('p2','/p2',1);
INSERT INTO files(id,project_id,path,sha256,language,indexed_at) VALUES (1,'p1','a.py','valid-hash','python',1),(2,'p2','b.py','valid-hash','python',1);
INSERT INTO symbols(id,file_id,name,kind,line_start,line_end) VALUES (1,1,'foo','function',1,2);
INSERT INTO symbols_fts(rowid,name,kind,signature,docstring) VALUES (1,'foo','function','',''),(999,'orphan','function','','');
INSERT INTO edges(kind,from_symbol_id,to_name,from_file_id,line) VALUES ('calls',1,'bar',1,2);
INSERT INTO cocos(id,language,version,priority,contract,wasm_path,manifest_path,installed_at) VALUES ('test/lang','test','1',1,'wasm/v1','/test.wasm','/test.toml','now');
