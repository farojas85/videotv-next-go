export interface User {
  id: string;
  name: string;
  email: string;
  subscription_status: string;
  is_admin: boolean;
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
  primary_image_url?: string | null;
  backdrop_image_url?: string | null;
}

export interface HomeResponse {
  status: string;
  profile: Profile;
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
