-- Replace all taxonomy data with a comprehensive, well-researched taxonomy.
-- 11 fields · 83 subfields · 5 top venues each.

TRUNCATE academic_venues, academic_subcategories, academic_fields RESTART IDENTITY CASCADE;

-- ============================================================
-- FIELDS
-- ============================================================
INSERT INTO academic_fields (name, sort_order) VALUES
  ('Computer Science',        1),
  ('Mathematics',             2),
  ('Physics',                 3),
  ('Biology',                 4),
  ('Chemistry',               5),
  ('Medicine & Health Sciences', 6),
  ('Psychology',              7),
  ('Economics',               8),
  ('Engineering',             9),
  ('Social Sciences',        10),
  ('Humanities',             11);

-- ============================================================
-- COMPUTER SCIENCE  (14 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Artificial Intelligence & Machine Learning', 1),
  ('Computer Vision',                            2),
  ('Natural Language Processing',                3),
  ('Systems & Architecture',                     4),
  ('Security & Privacy',                         5),
  ('Databases & Data Management',                6),
  ('Human-Computer Interaction',                 7),
  ('Computer Networks',                          8),
  ('Software Engineering',                       9),
  ('Programming Languages',                     10),
  ('Theory of Computation',                     11),
  ('Distributed Systems',                       12),
  ('Bioinformatics & Computational Biology',    13),
  ('Robotics',                                  14)
) AS s(name, ord)
WHERE f.name = 'Computer Science';

-- CS > Artificial Intelligence & Machine Learning
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Neural Information Processing Systems',                    'NeurIPS', 'conference', 1),
  ('International Conference on Machine Learning',             'ICML',    'conference', 2),
  ('International Conference on Learning Representations',     'ICLR',    'conference', 3),
  ('AAAI Conference on Artificial Intelligence',               'AAAI',    'conference', 4),
  ('Journal of Machine Learning Research',                     'JMLR',    'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Artificial Intelligence & Machine Learning';

-- CS > Computer Vision
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('IEEE/CVF Conference on Computer Vision and Pattern Recognition', 'CVPR',  'conference', 1),
  ('IEEE International Conference on Computer Vision',               'ICCV',  'conference', 2),
  ('European Conference on Computer Vision',                         'ECCV',  'conference', 3),
  ('IEEE Transactions on Pattern Analysis and Machine Intelligence', 'TPAMI', 'journal',    4),
  ('International Journal of Computer Vision',                       'IJCV',  'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Computer Vision';

-- CS > Natural Language Processing
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Annual Meeting of the Association for Computational Linguistics',   'ACL',   'conference', 1),
  ('Conference on Empirical Methods in Natural Language Processing',    'EMNLP', 'conference', 2),
  ('North American Chapter of the ACL',                                 'NAACL', 'conference', 3),
  ('Transactions of the Association for Computational Linguistics',     'TACL',  'journal',    4),
  ('Computational Linguistics',                                         'CL',    'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Natural Language Processing';

-- CS > Systems & Architecture
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('ACM Symposium on Operating Systems Principles',                                       'SOSP',    'conference', 1),
  ('USENIX Symposium on Operating Systems Design and Implementation',                     'OSDI',    'conference', 2),
  ('International Symposium on Computer Architecture',                                    'ISCA',    'conference', 3),
  ('ACM International Conference on Architectural Support for Programming Languages and Operating Systems', 'ASPLOS', 'conference', 4),
  ('ACM Transactions on Computer Systems',                                                'TOCS',    'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Systems & Architecture';

-- CS > Security & Privacy
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('IEEE Symposium on Security and Privacy',                    'IEEE S&P',      'conference', 1),
  ('ACM Conference on Computer and Communications Security',    'CCS',           'conference', 2),
  ('USENIX Security Symposium',                                 'USENIX Sec',    'conference', 3),
  ('Network and Distributed System Security Symposium',         'NDSS',          'conference', 4),
  ('IEEE Transactions on Information Forensics and Security',   'IEEE TIFS',     'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Security & Privacy';

-- CS > Databases & Data Management
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('ACM SIGMOD International Conference on Management of Data', 'SIGMOD', 'conference', 1),
  ('International Conference on Very Large Data Bases',         'VLDB',   'conference', 2),
  ('IEEE International Conference on Data Engineering',         'ICDE',   'conference', 3),
  ('ACM Transactions on Database Systems',                      'TODS',   'journal',    4),
  ('The VLDB Journal',                                          'VLDBJ',  'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Databases & Data Management';

-- CS > Human-Computer Interaction
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('ACM CHI Conference on Human Factors in Computing Systems',    'CHI',   'conference', 1),
  ('ACM Symposium on User Interface Software and Technology',     'UIST',  'conference', 2),
  ('ACM Conference on Computer-Supported Cooperative Work',       'CSCW',  'conference', 3),
  ('ACM Transactions on Computer-Human Interaction',              'TOCHI', 'journal',    4),
  ('International Journal of Human-Computer Studies',             'IJHCS', 'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Human-Computer Interaction';

-- CS > Computer Networks
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('ACM Special Interest Group on Data Communication',                   'SIGCOMM', 'conference', 1),
  ('IEEE International Conference on Computer Communications',           'INFOCOM', 'conference', 2),
  ('USENIX Symposium on Networked Systems Design and Implementation',    'NSDI',    'conference', 3),
  ('IEEE/ACM Transactions on Networking',                                'ToN',     'journal',    4),
  ('Computer Networks',                                                  'ComNet',  'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Computer Networks';

-- CS > Software Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('IEEE/ACM International Conference on Software Engineering',        'ICSE',  'conference', 1),
  ('ACM Joint European Software Engineering Conference and Symposium on the Foundations of Software Engineering', 'FSE', 'conference', 2),
  ('IEEE/ACM International Conference on Automated Software Engineering','ASE',  'conference', 3),
  ('IEEE Transactions on Software Engineering',                        'TSE',   'journal',    4),
  ('ACM Transactions on Software Engineering and Methodology',         'TOSEM', 'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Software Engineering';

-- CS > Programming Languages
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('ACM SIGPLAN Symposium on Principles of Programming Languages',                            'POPL',   'conference', 1),
  ('ACM SIGPLAN Conference on Programming Language Design and Implementation',                'PLDI',   'conference', 2),
  ('ACM SIGPLAN International Conference on Object-Oriented Programming, Systems, Languages, and Applications', 'OOPSLA', 'conference', 3),
  ('ACM Transactions on Programming Languages and Systems',                                   'TOPLAS', 'journal',    4),
  ('Journal of Functional Programming',                                                       'JFP',    'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Programming Languages';

-- CS > Theory of Computation
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('ACM Symposium on Theory of Computing',               'STOC',  'conference', 1),
  ('IEEE Symposium on Foundations of Computer Science',  'FOCS',  'conference', 2),
  ('ACM-SIAM Symposium on Discrete Algorithms',          'SODA',  'conference', 3),
  ('Journal of the ACM',                                 'JACM',  'journal',    4),
  ('SIAM Journal on Computing',                          'SICOMP','journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Theory of Computation';

-- CS > Distributed Systems
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('ACM Symposium on Principles of Distributed Computing',               'PODC',  'conference', 1),
  ('International Symposium on Distributed Computing',                   'DISC',  'conference', 2),
  ('European Conference on Computer Systems',                            'EuroSys','conference', 3),
  ('IEEE Transactions on Parallel and Distributed Systems',              'TPDS',  'journal',    4),
  ('Distributed Computing',                                              'DC',    'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Distributed Systems';

-- CS > Bioinformatics & Computational Biology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Research in Computational Molecular Biology',          'RECOMB',      'conference', 1),
  ('Intelligent Systems for Molecular Biology',            'ISMB',        'conference', 2),
  ('Bioinformatics',                                       'Bioinformatics','journal',  3),
  ('PLOS Computational Biology',                           'PLOS CompBio','journal',   4),
  ('Genome Research',                                      'Genome Res',  'journal',   5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Bioinformatics & Computational Biology';

-- CS > Robotics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('IEEE International Conference on Robotics and Automation',              'ICRA', 'conference', 1),
  ('IEEE/RSJ International Conference on Intelligent Robots and Systems',   'IROS', 'conference', 2),
  ('Robotics: Science and Systems',                                          'RSS',  'conference', 3),
  ('International Journal of Robotics Research',                             'IJRR', 'journal',    4),
  ('IEEE Transactions on Robotics',                                          'T-RO', 'journal',    5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Computer Science' AND s.name = 'Robotics';

-- ============================================================
-- MATHEMATICS  (8 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Algebra & Number Theory',             1),
  ('Analysis & Topology',                 2),
  ('Combinatorics & Graph Theory',        3),
  ('Probability & Statistics',            4),
  ('Numerical Analysis',                  5),
  ('Logic & Foundations',                 6),
  ('Geometry & Topology',                 7),
  ('Applied Mathematics',                 8)
) AS s(name, ord)
WHERE f.name = 'Mathematics';

-- Math > Algebra & Number Theory
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Annals of Mathematics',            'Ann. Math.',    'journal', 1),
  ('Inventiones Mathematicae',         'Invent. Math.', 'journal', 2),
  ('Journal of Algebra',               'J. Algebra',    'journal', 3),
  ('Journal of Number Theory',         'JNT',           'journal', 4),
  ('Algebra & Number Theory',          'ANT',           'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Mathematics' AND s.name = 'Algebra & Number Theory';

-- Math > Analysis & Topology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Annals of Mathematics',            'Ann. Math.',   'journal', 1),
  ('Journal of Functional Analysis',   'JFA',          'journal', 2),
  ('Advances in Mathematics',          'Adv. Math.',   'journal', 3),
  ('Transactions of the American Mathematical Society', 'Trans. AMS', 'journal', 4),
  ('Journal of Differential Equations','JDE',          'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Mathematics' AND s.name = 'Analysis & Topology';

-- Math > Combinatorics & Graph Theory
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Combinatorial Theory Series A', 'JCTA',     'journal', 1),
  ('Combinatorica',                            'Combinatorica','journal',2),
  ('SIAM Journal on Discrete Mathematics',     'SIDMA',    'journal', 3),
  ('European Journal of Combinatorics',        'EJC',      'journal', 4),
  ('Discrete Mathematics',                     'DM',       'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Mathematics' AND s.name = 'Combinatorics & Graph Theory';

-- Math > Probability & Statistics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Annals of Probability',                       'Ann. Probab.',  'journal', 1),
  ('Annals of Statistics',                        'Ann. Stat.',    'journal', 2),
  ('Journal of the American Statistical Association', 'JASA',      'journal', 3),
  ('Bernoulli',                                   'Bernoulli',     'journal', 4),
  ('Stochastic Processes and their Applications', 'SPA',           'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Mathematics' AND s.name = 'Probability & Statistics';

-- Math > Numerical Analysis
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Mathematics of Computation',          'Math. Comp.',  'journal', 1),
  ('SIAM Journal on Numerical Analysis',  'SINUM',        'journal', 2),
  ('Numerische Mathematik',               'Numer. Math.', 'journal', 3),
  ('IMA Journal of Numerical Analysis',   'IMA JNA',      'journal', 4),
  ('Journal of Computational Physics',    'JCP',          'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Mathematics' AND s.name = 'Numerical Analysis';

-- Math > Logic & Foundations
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Symbolic Logic',            'JSL',   'journal', 1),
  ('Annals of Pure and Applied Logic',     'APAL',  'journal', 2),
  ('Journal of Logic and Computation',     'JLC',   'journal', 3),
  ('Review of Symbolic Logic',             'RSL',   'journal', 4),
  ('Notre Dame Journal of Formal Logic',   'NDJFL', 'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Mathematics' AND s.name = 'Logic & Foundations';

-- Math > Geometry & Topology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Differential Geometry', 'JDG',        'journal', 1),
  ('Geometry & Topology',              'G&T',         'journal', 2),
  ('Acta Mathematica',                 'Acta Math.',  'journal', 3),
  ('Duke Mathematical Journal',        'Duke Math.',  'journal', 4),
  ('Algebraic & Geometric Topology',   'AGT',         'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Mathematics' AND s.name = 'Geometry & Topology';

-- Math > Applied Mathematics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('SIAM Journal on Applied Mathematics',          'SIAP',     'journal', 1),
  ('Communications on Pure and Applied Mathematics','CPAM',    'journal', 2),
  ('IMA Journal of Applied Mathematics',           'IMA JAM',  'journal', 3),
  ('Studies in Applied Mathematics',               'SAM',      'journal', 4),
  ('Journal of Nonlinear Science',                 'JNS',      'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Mathematics' AND s.name = 'Applied Mathematics';

-- ============================================================
-- PHYSICS  (8 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Condensed Matter Physics',         1),
  ('High Energy & Particle Physics',   2),
  ('Astrophysics & Cosmology',         3),
  ('Quantum Physics & Quantum Information', 4),
  ('Optics & Photonics',               5),
  ('Nuclear Physics',                  6),
  ('Plasma Physics',                   7),
  ('Statistical Physics',              8)
) AS s(name, ord)
WHERE f.name = 'Physics';

-- Physics > Condensed Matter
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Physical Review Letters',  'PRL',          'journal', 1),
  ('Physical Review B',        'PRB',          'journal', 2),
  ('Nature Materials',         'Nat. Mater.',  'journal', 3),
  ('Nature Physics',           'Nat. Phys.',   'journal', 4),
  ('Physical Review X',        'PRX',          'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Physics' AND s.name = 'Condensed Matter Physics';

-- Physics > High Energy & Particle Physics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Physical Review Letters',         'PRL',    'journal', 1),
  ('Physical Review D',               'PRD',    'journal', 2),
  ('Journal of High Energy Physics',  'JHEP',   'journal', 3),
  ('Nuclear Physics B',               'NPB',    'journal', 4),
  ('Physics Letters B',               'PLB',    'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Physics' AND s.name = 'High Energy & Particle Physics';

-- Physics > Astrophysics & Cosmology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Astrophysical Journal',                                'ApJ',           'journal', 1),
  ('Monthly Notices of the Royal Astronomical Society',    'MNRAS',         'journal', 2),
  ('Astronomy & Astrophysics',                             'A&A',           'journal', 3),
  ('Physical Review D',                                    'PRD',           'journal', 4),
  ('Nature Astronomy',                                     'Nat. Astron.',  'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Physics' AND s.name = 'Astrophysics & Cosmology';

-- Physics > Quantum Physics & Quantum Information
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Physical Review Letters',   'PRL',           'journal', 1),
  ('Physical Review A',         'PRA',           'journal', 2),
  ('Nature Physics',            'Nat. Phys.',    'journal', 3),
  ('Quantum',                   'Quantum',       'journal', 4),
  ('npj Quantum Information',   'npj QI',        'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Physics' AND s.name = 'Quantum Physics & Quantum Information';

-- Physics > Optics & Photonics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Optics Express',                                                 'Opt. Express',  'journal',    1),
  ('Optics Letters',                                                 'Opt. Lett.',    'journal',    2),
  ('Nature Photonics',                                               'Nat. Photon.',  'journal',    3),
  ('Physical Review Letters',                                        'PRL',           'journal',    4),
  ('Conference on Lasers and Electro-Optics',                        'CLEO',          'conference', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Physics' AND s.name = 'Optics & Photonics';

-- Physics > Nuclear Physics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Physical Review C',              'PRC',        'journal', 1),
  ('Nuclear Physics A',              'NPA',        'journal', 2),
  ('European Physical Journal A',    'EPJA',       'journal', 3),
  ('Physical Review Letters',        'PRL',        'journal', 4),
  ('Journal of Physics G',           'J. Phys. G', 'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Physics' AND s.name = 'Nuclear Physics';

-- Physics > Plasma Physics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Physics of Plasmas',                   'PoP',   'journal', 1),
  ('Nuclear Fusion',                       'NF',    'journal', 2),
  ('Physical Review Letters',              'PRL',   'journal', 3),
  ('Plasma Physics and Controlled Fusion', 'PPCF',  'journal', 4),
  ('Journal of Plasma Physics',            'JPP',   'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Physics' AND s.name = 'Plasma Physics';

-- Physics > Statistical Physics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Physical Review Letters',          'PRL',    'journal', 1),
  ('Physical Review E',                'PRE',    'journal', 2),
  ('Journal of Statistical Physics',   'JSP',    'journal', 3),
  ('Journal of Statistical Mechanics', 'JSTAT',  'journal', 4),
  ('Physical Review X',                'PRX',    'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Physics' AND s.name = 'Statistical Physics';

-- ============================================================
-- BIOLOGY  (8 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Molecular Biology & Genetics',         1),
  ('Cell Biology',                         2),
  ('Evolutionary Biology',                 3),
  ('Ecology & Environmental Biology',      4),
  ('Neuroscience',                         5),
  ('Microbiology',                         6),
  ('Developmental Biology',                7),
  ('Bioinformatics & Computational Biology', 8)
) AS s(name, ord)
WHERE f.name = 'Biology';

-- Biology > Molecular Biology & Genetics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Nature Genetics',          'Nat. Genet.',  'journal', 1),
  ('Cell',                     'Cell',         'journal', 2),
  ('Molecular Cell',           'Mol. Cell',    'journal', 3),
  ('Genes & Development',      'Genes Dev.',   'journal', 4),
  ('PNAS',                     'PNAS',         'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Biology' AND s.name = 'Molecular Biology & Genetics';

-- Biology > Cell Biology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Cell',                     'Cell',            'journal', 1),
  ('Journal of Cell Biology',  'JCB',             'journal', 2),
  ('Nature Cell Biology',      'Nat. Cell Biol.', 'journal', 3),
  ('Current Biology',          'Curr. Biol.',     'journal', 4),
  ('Developmental Cell',       'Dev. Cell',       'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Biology' AND s.name = 'Cell Biology';

-- Biology > Evolutionary Biology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Evolution',                        'Evolution',    'journal', 1),
  ('Molecular Biology and Evolution',  'MBE',          'journal', 2),
  ('Systematic Biology',               'Syst. Biol.',  'journal', 3),
  ('American Naturalist',              'Am. Nat.',     'journal', 4),
  ('PLOS Biology',                     'PLOS Biol.',   'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Biology' AND s.name = 'Evolutionary Biology';

-- Biology > Ecology & Environmental Biology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Ecology',                         'Ecology',         'journal', 1),
  ('Ecology Letters',                 'Ecol. Lett.',     'journal', 2),
  ('Global Change Biology',           'GCB',             'journal', 3),
  ('Journal of Ecology',              'J. Ecol.',        'journal', 4),
  ('Oecologia',                       'Oecologia',       'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Biology' AND s.name = 'Ecology & Environmental Biology';

-- Biology > Neuroscience
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Nature Neuroscience',         'Nat. Neurosci.',  'journal', 1),
  ('Neuron',                      'Neuron',          'journal', 2),
  ('Journal of Neuroscience',     'J. Neurosci.',    'journal', 3),
  ('eLife',                       'eLife',           'journal', 4),
  ('Current Biology',             'Curr. Biol.',     'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Biology' AND s.name = 'Neuroscience';

-- Biology > Microbiology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Nature Microbiology',                      'Nat. Microbiol.',  'journal', 1),
  ('mBio',                                     'mBio',             'journal', 2),
  ('Cell Host & Microbe',                      'Cell Host Microbe','journal', 3),
  ('Applied and Environmental Microbiology',   'AEM',              'journal', 4),
  ('ISME Journal',                             'ISME J.',          'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Biology' AND s.name = 'Microbiology';

-- Biology > Developmental Biology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Development',                'Development',     'journal', 1),
  ('Developmental Cell',         'Dev. Cell',       'journal', 2),
  ('Genes & Development',        'Genes Dev.',      'journal', 3),
  ('Nature Cell Biology',        'Nat. Cell Biol.', 'journal', 4),
  ('eLife',                      'eLife',           'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Biology' AND s.name = 'Developmental Biology';

-- Biology > Bioinformatics & Computational Biology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Research in Computational Molecular Biology', 'RECOMB',       'conference', 1),
  ('Bioinformatics',                              'Bioinformatics','journal',   2),
  ('PLOS Computational Biology',                  'PLOS CompBio', 'journal',   3),
  ('Genome Research',                             'Genome Res.',  'journal',   4),
  ('Nucleic Acids Research',                      'NAR',          'journal',   5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Biology' AND s.name = 'Bioinformatics & Computational Biology';

-- ============================================================
-- CHEMISTRY  (7 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Organic Chemistry',        1),
  ('Inorganic Chemistry',      2),
  ('Physical Chemistry',       3),
  ('Biochemistry',             4),
  ('Analytical Chemistry',     5),
  ('Materials Chemistry',      6),
  ('Computational Chemistry',  7)
) AS s(name, ord)
WHERE f.name = 'Chemistry';

-- Chemistry > Organic Chemistry
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of the American Chemical Society', 'JACS',      'journal', 1),
  ('Organic Letters',                          'Org. Lett.','journal', 2),
  ('Angewandte Chemie',                        'Angew. Chem.','journal',3),
  ('Journal of Organic Chemistry',             'JOC',       'journal', 4),
  ('Organic & Biomolecular Chemistry',         'OBC',       'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Chemistry' AND s.name = 'Organic Chemistry';

-- Chemistry > Inorganic Chemistry
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of the American Chemical Society', 'JACS',        'journal', 1),
  ('Inorganic Chemistry',                      'Inorg. Chem.','journal', 2),
  ('Dalton Transactions',                      'Dalton Trans.','journal',3),
  ('Angewandte Chemie',                        'Angew. Chem.','journal', 4),
  ('European Journal of Inorganic Chemistry',  'EJIC',        'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Chemistry' AND s.name = 'Inorganic Chemistry';

-- Chemistry > Physical Chemistry
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Physical Chemistry A/B/C',     'J. Phys. Chem.','journal', 1),
  ('Journal of Chemical Physics',             'JCP',           'journal', 2),
  ('Physical Chemistry Chemical Physics',     'PCCP',          'journal', 3),
  ('Journal of the American Chemical Society','JACS',          'journal', 4),
  ('Chemical Physics Letters',               'CPL',           'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Chemistry' AND s.name = 'Physical Chemistry';

-- Chemistry > Biochemistry
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Biological Chemistry', 'JBC',         'journal', 1),
  ('Biochemistry',                    'Biochemistry','journal', 2),
  ('FEBS Journal',                    'FEBS J.',     'journal', 3),
  ('Biochemical Journal',             'Biochem. J.', 'journal', 4),
  ('PNAS',                            'PNAS',        'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Chemistry' AND s.name = 'Biochemistry';

-- Chemistry > Analytical Chemistry
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Analytical Chemistry',         'Anal. Chem.', 'journal', 1),
  ('Analytica Chimica Acta',       'ACA',         'journal', 2),
  ('Analyst',                      'Analyst',     'journal', 3),
  ('Talanta',                      'Talanta',     'journal', 4),
  ('Journal of Chromatography A',  'JCA',         'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Chemistry' AND s.name = 'Analytical Chemistry';

-- Chemistry > Materials Chemistry
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Chemistry of Materials',         'Chem. Mater.','journal', 1),
  ('Advanced Materials',             'Adv. Mater.', 'journal', 2),
  ('ACS Nano',                       'ACS Nano',    'journal', 3),
  ('Nano Letters',                   'Nano Lett.',  'journal', 4),
  ('Journal of Materials Chemistry A','JMCA',       'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Chemistry' AND s.name = 'Materials Chemistry';

-- Chemistry > Computational Chemistry
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Chemical Theory and Computation',  'JCTC',  'journal', 1),
  ('Journal of Computational Chemistry',          'JCC',   'journal', 2),
  ('Journal of Chemical Information and Modeling','JCIM',  'journal', 3),
  ('Physical Chemistry Chemical Physics',         'PCCP',  'journal', 4),
  ('Journal of Physical Chemistry Letters',       'JPCL',  'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Chemistry' AND s.name = 'Computational Chemistry';

-- ============================================================
-- MEDICINE & HEALTH SCIENCES  (8 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Oncology',                       1),
  ('Cardiology',                     2),
  ('Neurology',                      3),
  ('Immunology & Infectious Disease', 4),
  ('Psychiatry & Mental Health',     5),
  ('Genomics & Precision Medicine',  6),
  ('Public Health & Epidemiology',   7),
  ('Pharmacology',                   8)
) AS s(name, ord)
WHERE f.name = 'Medicine & Health Sciences';

-- Medicine > Oncology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('New England Journal of Medicine', 'NEJM',   'journal', 1),
  ('Journal of Clinical Oncology',   'JCO',    'journal', 2),
  ('Cancer Cell',                    'Cancer Cell','journal',3),
  ('Nature Cancer',                  'Nat. Cancer','journal',4),
  ('Cancer Research',                'Cancer Res.','journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Medicine & Health Sciences' AND s.name = 'Oncology';

-- Medicine > Cardiology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('New England Journal of Medicine',           'NEJM',       'journal', 1),
  ('Journal of the American College of Cardiology','JACC',    'journal', 2),
  ('Circulation',                               'Circulation','journal', 3),
  ('European Heart Journal',                    'EHJ',        'journal', 4),
  ('JAMA Cardiology',                           'JAMA Cardiol.','journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Medicine & Health Sciences' AND s.name = 'Cardiology';

-- Medicine > Neurology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('New England Journal of Medicine',              'NEJM',    'journal', 1),
  ('Brain',                                        'Brain',   'journal', 2),
  ('Neurology',                                    'Neurology','journal',3),
  ('Annals of Neurology',                          'Ann. Neurol.','journal',4),
  ('Journal of Neurology, Neurosurgery & Psychiatry','JNNP', 'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Medicine & Health Sciences' AND s.name = 'Neurology';

-- Medicine > Immunology & Infectious Disease
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('New England Journal of Medicine',   'NEJM',          'journal', 1),
  ('Immunity',                          'Immunity',      'journal', 2),
  ('Nature Immunology',                 'Nat. Immunol.', 'journal', 3),
  ('Journal of Infectious Diseases',    'JID',           'journal', 4),
  ('The Lancet Infectious Diseases',    'Lancet ID',     'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Medicine & Health Sciences' AND s.name = 'Immunology & Infectious Disease';

-- Medicine > Psychiatry & Mental Health
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('JAMA Psychiatry',              'JAMA Psychiatry','journal', 1),
  ('American Journal of Psychiatry','AJP',           'journal', 2),
  ('Lancet Psychiatry',            'Lancet Psych.',  'journal', 3),
  ('Biological Psychiatry',        'Biol. Psychiatry','journal', 4),
  ('Molecular Psychiatry',         'Mol. Psychiatry','journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Medicine & Health Sciences' AND s.name = 'Psychiatry & Mental Health';

-- Medicine > Genomics & Precision Medicine
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Nature Genetics',                  'Nat. Genet.',  'journal', 1),
  ('Nature Medicine',                  'Nat. Med.',    'journal', 2),
  ('American Journal of Human Genetics','AJHG',        'journal', 3),
  ('Genome Research',                  'Genome Res.',  'journal', 4),
  ('Cell Genomics',                    'Cell Genomics','journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Medicine & Health Sciences' AND s.name = 'Genomics & Precision Medicine';

-- Medicine > Public Health & Epidemiology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Journal of Epidemiology',  'AJE',          'journal', 1),
  ('International Journal of Epidemiology','IJE',       'journal', 2),
  ('Epidemiology',                      'Epidemiology', 'journal', 3),
  ('Lancet Public Health',              'Lancet PH',    'journal', 4),
  ('American Journal of Public Health',  'AJPH',         'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Medicine & Health Sciences' AND s.name = 'Public Health & Epidemiology';

-- Medicine > Pharmacology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Pharmacology and Experimental Therapeutics', 'JPET',     'journal', 1),
  ('British Journal of Pharmacology',                       'BJP',      'journal', 2),
  ('Pharmacological Reviews',                               'Pharm. Rev.','journal',3),
  ('Trends in Pharmacological Sciences',                    'TIPS',     'journal', 4),
  ('Clinical Pharmacology & Therapeutics',                  'CPT',      'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Medicine & Health Sciences' AND s.name = 'Pharmacology';

-- ============================================================
-- PSYCHOLOGY  (6 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Cognitive Psychology',      1),
  ('Clinical Psychology',       2),
  ('Social Psychology',         3),
  ('Developmental Psychology',  4),
  ('Neuropsychology',           5),
  ('Behavioral Psychology',     6)
) AS s(name, ord)
WHERE f.name = 'Psychology';

-- Psychology > Cognitive Psychology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Psychological Science',                          'Psych. Sci.',  'journal', 1),
  ('Cognition',                                      'Cognition',    'journal', 2),
  ('Journal of Experimental Psychology: General',    'JEP:G',        'journal', 3),
  ('Memory & Cognition',                             'Mem. Cogn.',   'journal', 4),
  ('Journal of Memory and Language',                 'JML',          'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Psychology' AND s.name = 'Cognitive Psychology';

-- Psychology > Clinical Psychology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Consulting and Clinical Psychology', 'JCCP',      'journal', 1),
  ('Clinical Psychology Review',                   'CPR',       'journal', 2),
  ('Behaviour Research and Therapy',               'BRAT',      'journal', 3),
  ('Journal of Psychopathology and Clinical Science','JPCS',     'journal', 4),
  ('Journal of Clinical Psychology',               'JCP',       'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Psychology' AND s.name = 'Clinical Psychology';

-- Psychology > Social Psychology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Personality and Social Psychology', 'JPSP',  'journal', 1),
  ('Psychological Science',                        'Psych. Sci.','journal',2),
  ('Journal of Experimental Social Psychology',    'JESP',  'journal', 3),
  ('Social Psychological and Personality Science', 'SPPS',  'journal', 4),
  ('European Journal of Social Psychology',        'EJSP',  'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Psychology' AND s.name = 'Social Psychology';

-- Psychology > Developmental Psychology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Child Development',                        'Child Dev.',   'journal', 1),
  ('Developmental Psychology',                 'Dev. Psych.',  'journal', 2),
  ('Developmental Science',                    'Dev. Sci.',    'journal', 3),
  ('Journal of Child Psychology and Psychiatry','JCPP',        'journal', 4),
  ('Developmental Review',                     'Dev. Rev.',    'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Psychology' AND s.name = 'Developmental Psychology';

-- Psychology > Neuropsychology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Neuropsychology',                                        'Neuropsychology','journal',1),
  ('Cortex',                                                 'Cortex',        'journal',2),
  ('Neuropsychologia',                                       'Neuropsychologia','journal',3),
  ('Brain and Cognition',                                    'Brain Cogn.',   'journal',4),
  ('Journal of the International Neuropsychological Society','JINS',          'journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Psychology' AND s.name = 'Neuropsychology';

-- Psychology > Behavioral Psychology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Applied Behavior Analysis',             'JABA', 'journal', 1),
  ('Journal of the Experimental Analysis of Behavior','JEAB', 'journal', 2),
  ('Behavior Research Methods',                        'BRM',  'journal', 3),
  ('Behaviour Research and Therapy',                   'BRAT', 'journal', 4),
  ('Behavior Modification',                            'BM',   'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Psychology' AND s.name = 'Behavioral Psychology';

-- ============================================================
-- ECONOMICS  (6 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Microeconomics',       1),
  ('Macroeconomics',       2),
  ('Econometrics',         3),
  ('Behavioral Economics', 4),
  ('Development Economics',5),
  ('Financial Economics',  6)
) AS s(name, ord)
WHERE f.name = 'Economics';

-- Economics > Microeconomics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Economic Review',    'AER',   'journal', 1),
  ('Quarterly Journal of Economics','QJE', 'journal', 2),
  ('Review of Economic Studies',  'RES',   'journal', 3),
  ('Journal of Political Economy','JPE',   'journal', 4),
  ('Econometrica',                'Eca.',  'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Economics' AND s.name = 'Microeconomics';

-- Economics > Macroeconomics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Economic Review',       'AER',   'journal', 1),
  ('Journal of Monetary Economics',  'JME',   'journal', 2),
  ('Review of Economic Dynamics',    'RED',   'journal', 3),
  ('Journal of Economic Perspectives','JEP',  'journal', 4),
  ('American Economic Journal: Macroeconomics','AEJ:Macro','journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Economics' AND s.name = 'Macroeconomics';

-- Economics > Econometrics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Econometrica',                      'Eca.',  'journal', 1),
  ('Journal of Econometrics',           'JE',    'journal', 2),
  ('Review of Economics and Statistics','ReStat','journal', 3),
  ('Journal of Applied Econometrics',   'JAE',   'journal', 4),
  ('Econometric Theory',               'ET',    'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Economics' AND s.name = 'Econometrics';

-- Economics > Behavioral Economics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Economic Review',                     'AER',   'journal', 1),
  ('Quarterly Journal of Economics',               'QJE',   'journal', 2),
  ('Journal of Economic Behavior & Organization',  'JEBO',  'journal', 3),
  ('Journal of Economic Psychology',               'JEP',   'journal', 4),
  ('Journal of Behavioral Decision Making',        'JBDM',  'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Economics' AND s.name = 'Behavioral Economics';

-- Economics > Development Economics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Development Economics',   'JDE',   'journal', 1),
  ('World Development',                  'WD',    'journal', 2),
  ('American Economic Review',           'AER',   'journal', 3),
  ('Review of Economics and Statistics', 'ReStat','journal', 4),
  ('Journal of Economic Growth',         'JEG',   'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Economics' AND s.name = 'Development Economics';

-- Economics > Financial Economics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Finance',         'JF',    'journal', 1),
  ('Journal of Financial Economics','JFE','journal', 2),
  ('Review of Financial Studies', 'RFS',  'journal', 3),
  ('Review of Finance',           'RF',   'journal', 4),
  ('Journal of Financial and Quantitative Analysis','JFQA','journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Economics' AND s.name = 'Financial Economics';

-- ============================================================
-- ENGINEERING  (7 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Electrical & Electronic Engineering', 1),
  ('Mechanical Engineering',              2),
  ('Civil & Structural Engineering',      3),
  ('Chemical Engineering',                4),
  ('Biomedical Engineering',              5),
  ('Aerospace Engineering',               6),
  ('Materials Science & Engineering',     7)
) AS s(name, ord)
WHERE f.name = 'Engineering';

-- Engineering > Electrical & Electronic Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('IEEE Transactions on Industrial Electronics', 'IEEE TIE',  'journal',    1),
  ('IEEE Transactions on Power Electronics',      'IEEE TPEL', 'journal',    2),
  ('IEEE Journal of Solid-State Circuits',        'IEEE JSSC', 'journal',    3),
  ('IEEE International Solid-State Circuits Conference','ISSCC','conference', 4),
  ('Design Automation Conference',                'DAC',       'conference', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Engineering' AND s.name = 'Electrical & Electronic Engineering';

-- Engineering > Mechanical Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('International Journal of Mechanical Sciences',  'IJMS',   'journal', 1),
  ('Journal of Mechanical Design',                  'JMD',    'journal', 2),
  ('Mechanical Systems and Signal Processing',      'MSSP',   'journal', 3),
  ('Journal of the Mechanics and Physics of Solids','JMPS',   'journal', 4),
  ('Computer Methods in Applied Mechanics and Engineering','CMAME','journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Engineering' AND s.name = 'Mechanical Engineering';

-- Engineering > Civil & Structural Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Structural Engineering',                       'JSE',     'journal', 1),
  ('Engineering Structures',                                  'Eng. Struct.','journal',2),
  ('Journal of Geotechnical and Geoenvironmental Engineering','JGGE',    'journal', 3),
  ('Structural Safety',                                       'Struct. Saf.','journal',4),
  ('Computer-Aided Civil and Infrastructure Engineering',     'CACAIE',  'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Engineering' AND s.name = 'Civil & Structural Engineering';

-- Engineering > Chemical Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('AIChE Journal',                          'AIChE J.',  'journal', 1),
  ('Chemical Engineering Science',           'CES',       'journal', 2),
  ('Chemical Engineering Journal',           'CEJ',       'journal', 3),
  ('Industrial & Engineering Chemistry Research','I&ECR', 'journal', 4),
  ('Computers & Chemical Engineering',       'CCE',       'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Engineering' AND s.name = 'Chemical Engineering';

-- Engineering > Biomedical Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('IEEE Transactions on Biomedical Engineering', 'IEEE TBME','journal', 1),
  ('Biomaterials',                                'Biomaterials','journal',2),
  ('Lab on a Chip',                               'Lab Chip', 'journal', 3),
  ('Annals of Biomedical Engineering',            'Ann. BME', 'journal', 4),
  ('Acta Biomaterialia',                          'Acta Biom.','journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Engineering' AND s.name = 'Biomedical Engineering';

-- Engineering > Aerospace Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('AIAA Journal',                  'AIAA J.',    'journal', 1),
  ('Journal of Aircraft',           'J. Aircraft','journal', 2),
  ('Acta Astronautica',             'Acta Astro.','journal', 3),
  ('Aerospace Science and Technology','AST',      'journal', 4),
  ('Journal of Spacecraft and Rockets','JSR',     'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Engineering' AND s.name = 'Aerospace Engineering';

-- Engineering > Materials Science & Engineering
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Acta Materialia',            'Acta Mater.',  'journal', 1),
  ('Advanced Materials',         'Adv. Mater.',  'journal', 2),
  ('Nature Materials',           'Nat. Mater.',  'journal', 3),
  ('Journal of Materials Science','JMS',         'journal', 4),
  ('npj Computational Materials','npj Comp. Mat.','journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Engineering' AND s.name = 'Materials Science & Engineering';

-- ============================================================
-- SOCIAL SCIENCES  (6 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Sociology',             1),
  ('Political Science',     2),
  ('Anthropology',          3),
  ('Communication Studies', 4),
  ('Geography',             5),
  ('Education Research',    6)
) AS s(name, ord)
WHERE f.name = 'Social Sciences';

-- Social Sciences > Sociology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Sociological Review',  'ASR',   'journal', 1),
  ('American Journal of Sociology', 'AJS',   'journal', 2),
  ('Social Forces',                 'SF',    'journal', 3),
  ('Sociological Theory',           'ST',    'journal', 4),
  ('Sociology',                     'Sociology','journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Social Sciences' AND s.name = 'Sociology';

-- Social Sciences > Political Science
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Political Science Review', 'APSR', 'journal', 1),
  ('American Journal of Political Science','AJPS','journal',2),
  ('Journal of Politics',               'JOP',  'journal', 3),
  ('British Journal of Political Science','BJPS','journal', 4),
  ('Comparative Political Studies',     'CPS',  'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Social Sciences' AND s.name = 'Political Science';

-- Social Sciences > Anthropology
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Anthropologist',                   'AA',   'journal', 1),
  ('American Ethnologist',                      'AE',   'journal', 2),
  ('Cultural Anthropology',                     'CA',   'journal', 3),
  ('Annual Review of Anthropology',             'ARA',  'journal', 4),
  ('Journal of the Royal Anthropological Institute','JRAI','journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Social Sciences' AND s.name = 'Anthropology';

-- Social Sciences > Communication Studies
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Journal of Communication',             'JOC',  'journal', 1),
  ('Communication Research',               'CR',   'journal', 2),
  ('Human Communication Research',         'HCR',  'journal', 3),
  ('Communication Theory',                 'CT',   'journal', 4),
  ('International Journal of Communication','IJoC','journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Social Sciences' AND s.name = 'Communication Studies';

-- Social Sciences > Geography
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Annals of the American Association of Geographers','AAAG','journal',1),
  ('Progress in Human Geography',                     'PHG', 'journal',2),
  ('Transactions of the Institute of British Geographers','TIBG','journal',3),
  ('Environment and Planning A',                      'EPA', 'journal',4),
  ('Global Environmental Change',                     'GEC', 'journal',5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Social Sciences' AND s.name = 'Geography';

-- Social Sciences > Education Research
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Educational Research Journal',   'AERJ',  'journal', 1),
  ('Review of Educational Research',          'RER',   'journal', 2),
  ('Journal of Educational Psychology',       'JEP',   'journal', 3),
  ('Educational Researcher',                  'ER',    'journal', 4),
  ('British Educational Research Journal',    'BERJ',  'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Social Sciences' AND s.name = 'Education Research';

-- ============================================================
-- HUMANITIES  (5 subfields)
-- ============================================================
INSERT INTO academic_subcategories (field_id, name, sort_order)
SELECT f.id, s.name, s.ord FROM academic_fields f,
(VALUES
  ('Philosophy',                  1),
  ('History',                     2),
  ('Linguistics',                 3),
  ('Literature & Cultural Studies',4),
  ('Art History',                 5)
) AS s(name, ord)
WHERE f.name = 'Humanities';

-- Humanities > Philosophy
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Philosophical Review',     'Phil. Rev.',  'journal', 1),
  ('Mind',                     'Mind',        'journal', 2),
  ('Nous',                     'Nous',        'journal', 3),
  ('Philosophy & Public Affairs','PPA',       'journal', 4),
  ('Ethics',                   'Ethics',      'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Humanities' AND s.name = 'Philosophy';

-- Humanities > History
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('American Historical Review',  'AHR',   'journal', 1),
  ('Journal of Modern History',   'JMH',   'journal', 2),
  ('Past & Present',              'P&P',   'journal', 3),
  ('Historical Journal',          'HJ',    'journal', 4),
  ('Journal of Social History',   'JSH',   'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Humanities' AND s.name = 'History';

-- Humanities > Linguistics
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Language',                              'Language',   'journal', 1),
  ('Linguistic Inquiry',                    'LI',         'journal', 2),
  ('Journal of Linguistics',                'JL',         'journal', 3),
  ('Natural Language & Linguistic Theory',  'NLLT',       'journal', 4),
  ('Lingua',                                'Lingua',     'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Humanities' AND s.name = 'Linguistics';

-- Humanities > Literature & Cultural Studies
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('PMLA',             'PMLA',    'journal', 1),
  ('New Literary History','NLH',  'journal', 2),
  ('Critical Inquiry',  'CI',     'journal', 3),
  ('Representations',   'Repr.',  'journal', 4),
  ('ELH',               'ELH',   'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Humanities' AND s.name = 'Literature & Cultural Studies';

-- Humanities > Art History
INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
SELECT s.id, v.name, v.abbr, v.vtype, v.ord
FROM academic_subcategories s JOIN academic_fields f ON s.field_id = f.id,
(VALUES
  ('Art Bulletin',                                  'Art Bull.',  'journal', 1),
  ('Burlington Magazine',                           'Burl. Mag.', 'journal', 2),
  ('Journal of the Warburg and Courtauld Institutes','JWCI',      'journal', 3),
  ('Oxford Art Journal',                            'OAJ',        'journal', 4),
  ('Gesta',                                         'Gesta',      'journal', 5)
) AS v(name, abbr, vtype, ord)
WHERE f.name = 'Humanities' AND s.name = 'Art History';
