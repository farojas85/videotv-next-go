export interface CatalogPermissions {
  movies: boolean;
  series: boolean;
  adult: boolean;
}

export interface User {
  id: string;
  name: string;
  email: string;
  subscription_status: string;
  is_admin: boolean;
  catalog_permissions?: CatalogPermissions;
}

export interface Profile {
  id: string;
  name: string;
  avatar_url?: string | null;
  is_kids: boolean;
  has_pin: boolean;
}

export interface MediaItem {
  jellyfin_item_id: string;
  title: string;
  overview?: string | null;
  year?: number | null;
  rating?: string | null;
  genres: string[];
  type: 'Movie' | 'Series' | string;
  is_adult?: boolean;
  primary_image_url?: string | null;
  backdrop_image_url?: string | null;
}

export interface HomeResponse {
  status: string;
  is_admin?: boolean;
  profile: Profile;
  catalog_permissions?: CatalogPermissions;
  my_list_ids: string[];
  data: {
    featured: MediaItem[];
    continue_watching: Array<{
      progress_id: string;
      position_seconds: number;
      percentage: number;
      item: MediaItem;
    }>;
    my_list: MediaItem[];
    movies: MediaItem[];
    series: MediaItem[];
    adult?: MediaItem[];
    genres: Array<{ genre: string; items: MediaItem[] }>;
  };
}

export interface StreamResponse {
  status: string;
  data: {
    media: MediaItem;
    stream: {
      direct_stream_url: string;
      fallback_hls_url?: string | null;
      r2_key: string;
    };
    progress: {
      position_seconds: number;
      percentage: number;
    };
  };
}

export interface AdminUser {
  id: string;
  name: string;
  email: string;
  is_admin: boolean;
  subscription_status: 'active' | 'suspended' | string;
  catalog_permissions: CatalogPermissions;
  profiles_count: number;
  created_at?: string | null;
}

export interface AdminUsersSummary {
  total: number;
  active: number;
  suspended: number;
  admins: number;
  adult_enabled: number;
}

export interface AdminUsersResponse {
  status: string;
  summary: AdminUsersSummary;
  data: AdminUser[];
}

export interface AdminCatalogResponse {
  status: string;
  counts?: {
    movies: number;
    series: number;
    adult: number;
    total: number;
  };
  data: MediaItem[];
}
