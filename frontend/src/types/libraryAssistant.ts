export interface OrganizationPlanDocument {
  id: string;
  title: string;
  authors?: string;
  venue?: string;
  year?: string;
  from_collection: string;
}

export interface OrganizationPlanGroup {
  collection: string;
  rationale: string;
  /** The destination is a collection the reader already has. */
  existing?: boolean;
  /** How many papers that collection already holds. */
  existing_count?: number;
  documents: OrganizationPlanDocument[];
}

export interface OrganizationPlan {
  id: string;
  summary: string;
  parent_collection?: string;
  groups: OrganizationPlanGroup[];
  /** Papers in scope the plan leaves where they are. They can still be filed
   *  by hand during review. */
  unplaced?: OrganizationPlanDocument[];
  /** Papers in scope this plan did not read, because the scope is larger than
   *  one plan covers. */
  deferred?: number;
  planned_document_ids: string[];
  /** Every paper the plan authorizes, including the ones the model left
   *  unplaced — the set a replayed board may file. */
  scope_document_ids?: string[];
  /** When the server drops the plan. RFC 3339. */
  expires_at?: string;
}

/** One paper that actually moved, and where it came from — enough to undo. */
export interface OrganizationAppliedMove {
  document_id: string;
  from_collection: string;
  collection: string;
}

export interface OrganizationFailedMove {
  document_id: string;
  collection: string;
}

export interface OrganizationApplyResult {
  moved: number;
  collections_created_or_used: number;
  moves: OrganizationAppliedMove[];
  /** Destinations that did not exist before this apply. */
  created?: string[];
  failed?: OrganizationFailedMove[];
}

export interface OrganizationMove {
  document_id: string;
  collection: string;
}

/** What the organizer is working on: one collection's direct papers, an
 *  explicit selection, or — with neither — everything unfiled. */
export interface OrganizationScope {
  collection?: string;
  documentIDs?: string[];
  hint?: string;
  /** Keep the plan to collections that already exist. */
  existingOnly?: boolean;
}
