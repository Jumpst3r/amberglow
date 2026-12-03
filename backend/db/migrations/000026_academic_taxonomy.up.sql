CREATE TABLE IF NOT EXISTS academic_fields (
    id         SERIAL PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS academic_subcategories (
    id         SERIAL PRIMARY KEY,
    field_id   INTEGER NOT NULL REFERENCES academic_fields(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0,
    UNIQUE(field_id, name)
);

CREATE TABLE IF NOT EXISTS academic_venues (
    id             SERIAL PRIMARY KEY,
    subcategory_id INTEGER NOT NULL REFERENCES academic_subcategories(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    abbreviation   TEXT NOT NULL DEFAULT '',
    venue_type     TEXT NOT NULL DEFAULT 'conference',
    sort_order     INTEGER NOT NULL DEFAULT 0,
    UNIQUE(subcategory_id, name)
);

-- Seed: fields
INSERT INTO academic_fields (name, sort_order) VALUES
  ('Computer Science', 0),
  ('Mathematics', 1),
  ('Physics', 2),
  ('Biology', 3),
  ('Chemistry', 4),
  ('Medicine', 5),
  ('Psychology', 6),
  ('Economics', 7),
  ('Engineering', 8),
  ('Social Sciences', 9),
  ('Humanities', 10)
ON CONFLICT (name) DO NOTHING;

-- Seed: CS subcategories
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT id, sub.name, sub.ord FROM academic_fields, (VALUES
  ('Artificial Intelligence & Machine Learning', 0),
  ('Systems & Architecture', 1),
  ('Security & Privacy', 2),
  ('Databases & Data Management', 3),
  ('Human-Computer Interaction', 4),
  ('Computer Networks', 5),
  ('Software Engineering', 6),
  ('Programming Languages', 7),
  ('Theory of Computation', 8),
  ('Computer Vision', 9),
  ('Natural Language Processing', 10),
  ('Distributed Systems', 11),
  ('Bioinformatics', 12)
) AS sub(name, ord)
WHERE academic_fields.name = 'Computer Science'
ON CONFLICT (field_id, name) DO NOTHING;

-- Seed: Math subcategories
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT id, sub.name, sub.ord FROM academic_fields, (VALUES
  ('Algebra', 0),
  ('Analysis', 1),
  ('Geometry & Topology', 2),
  ('Combinatorics', 3),
  ('Statistics & Probability', 4),
  ('Number Theory', 5),
  ('Logic & Foundations', 6)
) AS sub(name, ord)
WHERE academic_fields.name = 'Mathematics'
ON CONFLICT (field_id, name) DO NOTHING;

-- Seed: Physics subcategories
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT id, sub.name, sub.ord FROM academic_fields, (VALUES
  ('Condensed Matter', 0),
  ('High Energy Physics', 1),
  ('Astrophysics & Cosmology', 2),
  ('Quantum Physics', 3),
  ('Optics & Photonics', 4)
) AS sub(name, ord)
WHERE academic_fields.name = 'Physics'
ON CONFLICT (field_id, name) DO NOTHING;

-- Seed: Biology subcategories
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT id, sub.name, sub.ord FROM academic_fields, (VALUES
  ('Genetics & Genomics', 0),
  ('Molecular Biology', 1),
  ('Ecology', 2),
  ('Neuroscience', 3),
  ('Cell Biology', 4),
  ('Evolutionary Biology', 5)
) AS sub(name, ord)
WHERE academic_fields.name = 'Biology'
ON CONFLICT (field_id, name) DO NOTHING;

-- Seed: venues for CS > Security & Privacy
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s
JOIN academic_fields f ON s.field_id = f.id, (VALUES
  ('IEEE Symposium on Security and Privacy', 'IEEE S&P', 'conference', 0),
  ('ACM Conference on Computer and Communications Security', 'CCS', 'conference', 1),
  ('USENIX Security Symposium', 'USENIX Security', 'conference', 2),
  ('Network and Distributed System Security Symposium', 'NDSS', 'conference', 3),
  ('European Symposium on Research in Computer Security', 'ESORICS', 'conference', 4),
  ('ACM Conference on Computer Security', 'AsiaCCS', 'conference', 5),
  ('IEEE European Symposium on Security and Privacy', 'Euro S&P', 'conference', 6),
  ('ACM Workshop on Privacy in the Electronic Society', 'WPES', 'conference', 7),
  ('Privacy Enhancing Technologies Symposium', 'PETS', 'conference', 8),
  ('Transactions on Information Forensics and Security', 'IEEE TIFS', 'journal', 9),
  ('ACM Transactions on Privacy and Security', 'TOPS', 'journal', 10),
  ('Journal of Cryptology', 'JoC', 'journal', 11),
  ('Computers & Security', 'C&S', 'journal', 12)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Security & Privacy'
ON CONFLICT (subcategory_id, name) DO NOTHING;

-- Seed: venues for CS > AI & ML
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s
JOIN academic_fields f ON s.field_id = f.id, (VALUES
  ('Neural Information Processing Systems', 'NeurIPS', 'conference', 0),
  ('International Conference on Machine Learning', 'ICML', 'conference', 1),
  ('International Conference on Learning Representations', 'ICLR', 'conference', 2),
  ('AAAI Conference on Artificial Intelligence', 'AAAI', 'conference', 3),
  ('International Joint Conference on Artificial Intelligence', 'IJCAI', 'conference', 4),
  ('IEEE/CVF Conference on Computer Vision and Pattern Recognition', 'CVPR', 'conference', 5),
  ('European Conference on Computer Vision', 'ECCV', 'conference', 6),
  ('ACL Anthology: Annual Meeting of the ACL', 'ACL', 'conference', 7),
  ('Journal of Machine Learning Research', 'JMLR', 'journal', 8),
  ('Transactions on Neural Networks and Learning Systems', 'IEEE TNNLS', 'journal', 9),
  ('Artificial Intelligence', 'AIJ', 'journal', 10)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Artificial Intelligence & Machine Learning'
ON CONFLICT (subcategory_id, name) DO NOTHING;

-- Seed: venues for CS > Systems
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s
JOIN academic_fields f ON s.field_id = f.id, (VALUES
  ('USENIX Symposium on Operating Systems Design and Implementation', 'OSDI', 'conference', 0),
  ('ACM Symposium on Operating Systems Principles', 'SOSP', 'conference', 1),
  ('USENIX Annual Technical Conference', 'USENIX ATC', 'conference', 2),
  ('International Symposium on Computer Architecture', 'ISCA', 'conference', 3),
  ('IEEE International Symposium on High-Performance Computer Architecture', 'HPCA', 'conference', 4),
  ('ACM International Conference on Architectural Support for Programming Languages and Operating Systems', 'ASPLOS', 'conference', 5),
  ('ACM Transactions on Computer Systems', 'TOCS', 'journal', 6)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Systems & Architecture'
ON CONFLICT (subcategory_id, name) DO NOTHING;

-- Seed: venues for CS > Databases
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s
JOIN academic_fields f ON s.field_id = f.id, (VALUES
  ('ACM SIGMOD International Conference on Management of Data', 'SIGMOD', 'conference', 0),
  ('International Conference on Very Large Data Bases', 'VLDB', 'conference', 1),
  ('IEEE International Conference on Data Engineering', 'ICDE', 'conference', 2),
  ('ACM Symposium on Principles of Database Systems', 'PODS', 'conference', 3),
  ('ACM Transactions on Database Systems', 'TODS', 'journal', 4),
  ('The VLDB Journal', 'VLDBJ', 'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Databases & Data Management'
ON CONFLICT (subcategory_id, name) DO NOTHING;

-- Seed: venues for CS > HCI
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s
JOIN academic_fields f ON s.field_id = f.id, (VALUES
  ('ACM CHI Conference on Human Factors in Computing Systems', 'CHI', 'conference', 0),
  ('ACM UIST Symposium on User Interface Software and Technology', 'UIST', 'conference', 1),
  ('ACM CSCW Conference on Computer-Supported Cooperative Work', 'CSCW', 'conference', 2),
  ('ACM Transactions on Computer-Human Interaction', 'TOCHI', 'journal', 3),
  ('Human-Computer Interaction', 'HCI Journal', 'journal', 4)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Human-Computer Interaction'
ON CONFLICT (subcategory_id, name) DO NOTHING;

-- Seed: venues for CS > Software Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s
JOIN academic_fields f ON s.field_id = f.id, (VALUES
  ('IEEE/ACM International Conference on Software Engineering', 'ICSE', 'conference', 0),
  ('ACM SIGSOFT Symposium on Foundations of Software Engineering', 'FSE', 'conference', 1),
  ('ACM/IEEE International Conference on Automated Software Engineering', 'ASE', 'conference', 2),
  ('IEEE Transactions on Software Engineering', 'TSE', 'journal', 3),
  ('ACM Transactions on Software Engineering and Methodology', 'TOSEM', 'journal', 4),
  ('Empirical Software Engineering', 'EMSE', 'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Software Engineering'
ON CONFLICT (subcategory_id, name) DO NOTHING;

-- Seed: venues for CS > NLP
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s
JOIN academic_fields f ON s.field_id = f.id, (VALUES
  ('Annual Meeting of the Association for Computational Linguistics', 'ACL', 'conference', 0),
  ('Conference on Empirical Methods in Natural Language Processing', 'EMNLP', 'conference', 1),
  ('North American Chapter of the ACL', 'NAACL', 'conference', 2),
  ('Conference on Computational Natural Language Learning', 'CoNLL', 'conference', 3),
  ('Transactions of the Association for Computational Linguistics', 'TACL', 'journal', 4),
  ('Computational Linguistics', 'CL', 'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Natural Language Processing'
ON CONFLICT (subcategory_id, name) DO NOTHING;

-- Seed: venues for CS > Distributed Systems
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s
JOIN academic_fields f ON s.field_id = f.id, (VALUES
  ('ACM Symposium on Principles of Distributed Computing', 'PODC', 'conference', 0),
  ('International Symposium on Distributed Computing', 'DISC', 'conference', 1),
  ('USENIX Symposium on Networked Systems Design and Implementation', 'NSDI', 'conference', 2),
  ('ACM Transactions on Computer Systems', 'TOCS', 'journal', 3),
  ('Distributed Computing', 'DC', 'journal', 4)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Distributed Systems'
ON CONFLICT (subcategory_id, name) DO NOTHING;

-- Seed: venues for Economics
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT id, sub.name, sub.ord FROM academic_fields, (VALUES
  ('Microeconomics', 0),
  ('Macroeconomics', 1),
  ('Econometrics', 2),
  ('Finance', 3),
  ('Behavioral Economics', 4),
  ('Development Economics', 5)
) AS sub(name, ord)
WHERE academic_fields.name = 'Economics'
ON CONFLICT (field_id, name) DO NOTHING;

-- Seed: venues for Psychology
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT id, sub.name, sub.ord FROM academic_fields, (VALUES
  ('Cognitive Psychology', 0),
  ('Clinical Psychology', 1),
  ('Social Psychology', 2),
  ('Developmental Psychology', 3),
  ('Neuropsychology', 4)
) AS sub(name, ord)
WHERE academic_fields.name = 'Psychology'
ON CONFLICT (field_id, name) DO NOTHING;

-- Seed: venues for Medicine
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT id, sub.name, sub.ord FROM academic_fields, (VALUES
  ('Oncology', 0),
  ('Cardiology', 1),
  ('Neurology', 2),
  ('Infectious Disease', 3),
  ('Epidemiology', 4),
  ('Pharmacology', 5)
) AS sub(name, ord)
WHERE academic_fields.name = 'Medicine'
ON CONFLICT (field_id, name) DO NOTHING;
