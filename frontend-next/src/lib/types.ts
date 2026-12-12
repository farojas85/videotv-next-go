export interface CatalogPermissions {
  movies: boolean;
  series: boolean;
  adult: boolean;
}

export interface User {
  id: string;
  name: string;
  username: string;
  email?: string | null;
  subscription_status: string;
  is_admin: boolean;
  must_change_password?: boolean;
  max_profiles?: number;
  allow_kids_profile?: boolean;
  catalog_permissions?: CatalogPermissions;
}

export interface ProfilePreferences {
  audio_language?: string;
  [key: string]: unknown;
}

export interface Profile {
  id: string;
  name: string;
  avatar_url?: string | null;
  is_kids: boolean;
  has_pin: boolean;
  preferences?: ProfilePreferences;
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
  episodes_count?: number;
  seasons_count?: number;
  season?: number;
  episode?: number;
  episode_title?: string;
  primary_image_url?: string | null;
  backdrop_image_url?: string | null;
}

export interface EpisodeItem {
  jellyfin_item_id: string;
  title: string;
  series_title: string;
  season: number;
  episode: number;
  overview?: string | null;
  duration_seconds?: number;
  runtime_ticks?: number;
  thumbnail_url?: string | null;
}

export interface SeriesEpisodesResponse {
  status: string;
  data: {
    series_id: string;
    title: string;
    episodes: EpisodeItem[];
  };
}

export interface MediaDetailResponse {
  status: string;
  data: {
    media: MediaItem;
    duration_seconds?: number;
    resolution?: string;
    episodes: EpisodeItem[];
    in_my_list: boolean;
    progress: {
      position_seconds: number;
      percentage: number;
    };
    similar: MediaItem[];
  };
}

export interface HomeResponse {
  status: string;
  is_admin?: boolean;
  user?: {
    id: string;
    name: string;
    username: string;
    is_admin: boolean;
  };
  profile: Profile;
  catalog_permissions?: CatalogPermissions;
  my_list_ids: string[];
  data: {
    featured: MediaItem[];
    trending?: MediaItem[];
    newest?: MediaItem[];
    recommended?: MediaItem[];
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

export interface StreamMediaInfo {
  container?: string;
  video_codec?: string;
  audio_codec?: string;
  resolution?: string;
  duration_seconds?: number;
}

export interface AudioTrack {
  index: number;
  track_order: number;
  display_title: string;
  title?: string;
  language: string;
  language_code: string | null;
  codec: string;
  channels?: number;
  is_default: boolean;
  is_selected: boolean;
}

export interface SubtitleTrack {
  index: number;
  codec: string;
  language?: string;
  title?: string;
  is_default?: boolean;
}

export interface ExternalSubtitle {
  language: string;
  format: string;
  url: string;
}

export interface StreamResponse {
  status: string;
  data: {
    media: MediaItem;
    playable_item_id?: string;
    active_episode?: EpisodeItem | null;
    episodes?: EpisodeItem[];
    next_episode?: EpisodeItem | null;
    stream: {
      recommended_mode?: 'direct' | 'remux' | 'transcode' | 'hls';
      can_direct_play?: boolean;
      allow_force_transcode?: boolean;
      reason?: string;
      direct_stream_url: string;
      compatible_stream_url?: string;
      fallback_hls_url?: string | null;
      selected_audio_stream_index?: number | null;
      selected_audio_track_order?: number | null;
      preferred_audio_language?: string;
      has_multiple_audio_tracks?: boolean;
      audio_tracks?: AudioTrack[];
      subtitle_tracks?: SubtitleTrack[];
      external_subtitles?: ExternalSubtitle[];
      media_info?: StreamMediaInfo;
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
  username: string;
  email?: string | null;
  is_admin: boolean;
  subscription_status: 'active' | 'suspended' | string;
  catalog_permissions: CatalogPermissions;
  max_profiles: number;
  allow_kids_profile: boolean;
  profiles_count: number;
  kids_profiles_count?: number;
  active_profiles_count?: number;
  failed_login_attempts?: number;
  locked_until?: string | null;
  is_locked?: boolean;
  must_change_password?: boolean;
  created_at?: string | null;
}

export interface AdminUserProfile {
  id: string;
  name: string;
  avatar_url?: string | null;
  is_kids: boolean;
  has_pin: boolean;
  is_active: boolean;
  restriction_reason?: '' | 'kids_disabled' | 'over_limit';
  created_at?: string | null;
}

export interface AdminUserProfilesResponse {
  status: string;
  max_profiles: number;
  allow_kids_profile: boolean;
  active_count: number;
  total_count: number;
  data: AdminUserProfile[];
}

export interface AdminUsersSummary {
  total: number;
  active: number;
  suspended: number;
  admins: number;
  adult_enabled: number;
  kids_enabled?: number;
  multi_profile?: number;
  locked?: number;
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

export interface AdminSeriesSummary {
  jellyfin_item_id: string;
  title: string;
  year?: number | null;
  folder_name: string;
  episodes_count: number;
  seasons_count: number;
  latest_season: number;
  next_episode: number;
  season_next_episode?: Record<string, number>;
  is_adult: boolean;
  poster_url?: string | null;
}

export interface AdminSeriesResponse {
  status: string;
  data: AdminSeriesSummary[];
}
